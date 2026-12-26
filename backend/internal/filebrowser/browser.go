// Package filebrowser is what the employee web file browser does with the File
// Share module's WebDAV server: list, download, upload, make folders, rename,
// search and (see trash.go) delete. Every method starts by running the path
// through webdavfs.Resolve, so a person can only ever reach their own folder,
// their groups' folders and "shared" — a refused path never reaches WebDAV.
package filebrowser

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"it-platform/backend/internal/webdavfs"
)

// ErrBadName means a file or folder name (or search text) can't be used.
var ErrBadName = errors.New("bad name")

// Item is one row in the web view. Label is only set for the top-level
// folders; Name is the real folder/file name (or, in search results, the full
// path from the top, in the same form List and Open accept).
type Item struct {
	Name     string
	Label    string
	Dir      bool
	Size     int64
	Modified time.Time
}

// Browser works for one signed-in person.
type Browser struct {
	c      *webdavfs.Client
	self   string
	groups []string
	own    bool // limited to their own folder
	idx    *Index
	now    func() time.Time
}

func New(c *webdavfs.Client, self string, groups []string, idx *Index) *Browser {
	return &Browser{c: c, self: self, groups: groups, idx: idx, now: time.Now}
}

// ValidName says whether text can be a file or folder name.
func ValidName(n string) error {
	if strings.TrimSpace(n) == "" || n == "." || n == ".." || len(n) > 255 || !utf8.ValidString(n) {
		return ErrBadName
	}
	for _, r := range n {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			return ErrBadName
		}
	}
	return nil
}

func top(p string) string { return strings.SplitN(strings.TrimPrefix(p, "/"), "/", 2)[0] }

func (b *Browser) touch(p string) { b.idx.drop(top(p)) }

// folder resolves a path that must be inside one of the three folders (not the virtual root).
func (b *Browser) folder(p string) (string, error) {
	clean, err := webdavfs.Resolve(p, b.self, b.groups)
	if err != nil {
		return "", err
	}
	if clean == "" {
		return "", ErrBadName
	}
	if b.own && top(clean) != b.self {
		return "", webdavfs.ErrNotAllowed
	}
	return clean, nil
}

func (b *Browser) label(root string) string {
	switch root {
	case b.self:
		return "My files"
	case "shared":
		return "Shared"
	}
	return root
}

// List shows one folder: folders first, then files, each A–Z ignoring case.
// "" is the virtual root with the person's folders.
func (b *Browser) List(ctx context.Context, p string) ([]Item, error) {
	clean, err := webdavfs.Resolve(p, b.self, b.groups)
	if err != nil {
		return nil, err
	}
	if clean == "" {
		var out []Item
		for _, r := range webdavfs.Roots(b.self, b.groups) {
			out = append(out, Item{Name: r, Label: b.label(r), Dir: true})
		}
		return out, nil
	}
	entries, err := b.c.List(ctx, clean)
	if errors.Is(err, webdavfs.ErrMissing) && !strings.Contains(strings.TrimPrefix(clean, "/"), "/") {
		return []Item{}, nil // a top-level folder that hasn't been created yet is just empty
	}
	if err != nil {
		return nil, err
	}
	out := make([]Item, 0, len(entries))
	for _, e := range entries {
		out = append(out, Item{Name: e.Name, Dir: e.Dir, Size: e.Size, Modified: e.Modified})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

// Open streams a file; the caller closes the reader. A folder is ErrMissing.
func (b *Browser) Open(ctx context.Context, p string) (io.ReadCloser, int64, string, error) {
	clean, err := b.folder(p)
	if err != nil {
		return nil, 0, "", err
	}
	e, err := b.c.Stat(ctx, clean)
	if err != nil {
		return nil, 0, "", err
	}
	if e.Dir {
		return nil, 0, "", webdavfs.ErrMissing
	}
	rc, size, err := b.c.Open(ctx, clean)
	if err != nil {
		return nil, 0, "", err
	}
	return rc, size, path.Base(clean), nil
}

// numbered gives "name (2).ext" style alternatives; a leading dot is not an extension.
func numbered(name string, n int) string {
	ext := path.Ext(name)
	base := strings.TrimSuffix(name, ext)
	if base == "" {
		base, ext = name, ""
	}
	return fmt.Sprintf("%s (%d)%s", base, n, ext)
}

// Upload saves a file into dir without ever overwriting: a taken name becomes
// "name (2).ext", "name (3).ext", … It returns the name it was saved under.
func (b *Browser) Upload(ctx context.Context, dir, name string, body io.Reader) (string, error) {
	clean, err := b.folder(dir)
	if err != nil {
		return "", err
	}
	if err := ValidName(name); err != nil {
		return "", err
	}
	candidate := name
	for n := 2; ; n++ {
		taken, err := b.c.Exists(ctx, clean+"/"+candidate)
		if err != nil {
			return "", err
		}
		if !taken {
			break
		}
		if n > 1000 {
			return "", webdavfs.ErrExists
		}
		candidate = numbered(name, n)
	}
	if err := b.c.Put(ctx, clean+"/"+candidate, body); err != nil {
		return "", err
	}
	b.touch(clean)
	return candidate, nil
}

// NewFolder makes a folder inside dir; a taken name is ErrExists.
func (b *Browser) NewFolder(ctx context.Context, dir, name string) error {
	clean, err := b.folder(dir)
	if err != nil {
		return err
	}
	if err := ValidName(name); err != nil {
		return err
	}
	taken, err := b.c.Exists(ctx, clean+"/"+name)
	if err != nil {
		return err
	}
	if taken {
		return webdavfs.ErrExists
	}
	if err := b.c.Mkdir(ctx, clean+"/"+name); err != nil {
		return err
	}
	b.touch(clean)
	return nil
}

// Rename changes the name of a file or folder in place; a taken name is
// ErrExists and nothing is overwritten. The three top-level folders are fixed.
func (b *Browser) Rename(ctx context.Context, p, newName string) error {
	clean, err := b.folder(p)
	if err != nil {
		return err
	}
	if !strings.Contains(strings.TrimPrefix(clean, "/"), "/") {
		return ErrBadName
	}
	if err := ValidName(newName); err != nil {
		return err
	}
	if err := b.c.Move(ctx, clean, path.Dir(clean)+"/"+newName); err != nil {
		return err
	}
	b.touch(clean)
	return nil
}
