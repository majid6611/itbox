package lib

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strings"

	"golang.org/x/sys/unix"
)

// Called after the upstream permission, lock, conditional and range checks.
// ITBox uses a single Linux data volume. No staged bytes have a directory
// entry while the request is in progress, even if the server is killed.
func (u *handlerUser) publishUpload(w http.ResponseWriter, r *http.Request, name string, full bool, span updateRange, previous os.FileInfo) {
	dir, ok := u.FileSystem.(Dir)
	if !ok || strings.HasSuffix(name, "/") || previous != nil && !previous.Mode().IsRegular() {
		http.Error(w, "unsupported upload target", http.StatusConflict)
		return
	}
	info, err := replaceFile(string(dir.Dir), name, r, full, span, previous)
	if err != nil {
		status := http.StatusInternalServerError
		switch {
		case errors.Is(err, unix.ENOSPC), errors.Is(err, unix.EDQUOT):
			status = http.StatusInsufficientStorage
		case errors.Is(err, io.ErrUnexpectedEOF):
			status = http.StatusBadRequest
		case errors.Is(err, unix.ENOENT), errors.Is(err, unix.EEXIST), errors.Is(err, unix.ELOOP), errors.Is(err, unix.ENOTDIR):
			status = http.StatusConflict
		case errors.Is(err, unix.EACCES), errors.Is(err, unix.EPERM):
			status = http.StatusForbidden
		case errors.Is(err, errRangeLength):
			status = http.StatusRequestedRangeNotSatisfiable
		}
		http.Error(w, http.StatusText(status), status)
		return
	}
	etag, _ := findPartialETag(r.Context(), info)
	w.Header().Set("ETag", etag)
	if !full && previous != nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.WriteHeader(http.StatusCreated)
}

var errRangeLength = errors.New("wrong range length")

func replaceFile(root, name string, r *http.Request, full bool, span updateRange, previous os.FileInfo) (os.FileInfo, error) {
	base, err := unix.Open(root, unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(base)
	folder, leaf := path.Split(strings.TrimPrefix(path.Clean("/"+name), "/"))
	parent, err := unix.Openat2(base, path.Clean(folder), &unix.OpenHow{
		Flags:   unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_RDONLY,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS,
	})
	if err != nil {
		return nil, err
	}
	defer unix.Close(parent)
	fd, err := unix.Openat(parent, ".", unix.O_TMPFILE|unix.O_RDWR|unix.O_CLOEXEC, 0666)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), leaf)
	defer f.Close()
	if previous != nil {
		var st unix.Stat_t
		if err := unix.Fstatat(parent, leaf, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return nil, err
		}
		if st.Mode&unix.S_IFMT != unix.S_IFREG {
			return nil, unix.ELOOP
		}
		if err := f.Chown(int(st.Uid), int(st.Gid)); err != nil {
			return nil, err
		}
		if err := f.Chmod(previous.Mode().Perm()); err != nil {
			return nil, err
		}
		if !full {
			old, err := unix.Openat(parent, leaf, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
			if err != nil {
				return nil, err
			}
			src := os.NewFile(uintptr(old), leaf)
			defer src.Close()
			if _, err = io.Copy(f, src); err != nil {
				return nil, err
			}
		}
	}
	if _, err = f.Seek(span.offset, io.SeekStart); err != nil {
		return nil, err
	}
	var body io.Reader = r.Body
	if span.hasEnd {
		body = io.LimitReader(body, span.end-span.offset+2)
	}
	n, err := io.Copy(f, body)
	if err != nil {
		return nil, err
	}
	if span.hasEnd && n != span.end-span.offset+1 {
		return nil, errRangeLength
	}
	if r.ContentLength >= 0 && n != r.ContentLength {
		return nil, io.ErrUnexpectedEOF
	}
	if err = f.Sync(); err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if err = r.Context().Err(); err != nil {
		return nil, err
	}
	// linkat publishes a new file without clobbering a concurrent create.
	// For replacement, rename the complete inode over the original.
	link := leaf
	if previous != nil {
		link = ".itbox-" + rand.Text()
	}
	if err = unix.Linkat(unix.AT_FDCWD, fmt.Sprintf("/proc/self/fd/%d", fd), parent, link, unix.AT_SYMLINK_FOLLOW); err != nil {
		return nil, err
	}
	if previous != nil {
		if err = unix.Renameat(parent, link, parent, leaf); err != nil {
			unix.Unlinkat(parent, link, 0)
			return nil, err
		}
	}
	if err = unix.Fsync(parent); err != nil {
		return nil, err
	}
	return info, nil
}
