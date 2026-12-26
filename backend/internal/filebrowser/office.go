// What the office editor needs on top of the file browser: blank documents,
// and saving back without ever destroying something the person didn't open.
package filebrowser

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"io"
	"path"
	"strings"

	"it-platform/backend/internal/webdavfs"
)

// Made by scripts/make-blank-documents.py, with Arial as the font.
//
//go:embed blank/blank.docx blank/blank.xlsx blank/blank.pptx
var blanks embed.FS

// Stat describes one file the person may reach; a folder is ErrMissing.
func (b *Browser) Stat(ctx context.Context, p string) (string, webdavfs.Entry, error) {
	clean, err := b.folder(p)
	if err != nil {
		return "", webdavfs.Entry{}, err
	}
	e, err := b.c.Stat(ctx, clean)
	if err != nil {
		return "", webdavfs.Entry{}, err
	}
	if e.Dir {
		return "", webdavfs.Entry{}, webdavfs.ErrMissing
	}
	return clean, e, nil
}

// OwnOnly limits the browser to the person's own folder: where the work of
// someone whose account is off may still go.
func (b *Browser) OwnOnly() *Browser {
	c := *b
	c.own = true
	return &c
}

// CanReach says whether p is in a folder this browser may use.
func (b *Browser) CanReach(p string) bool {
	_, err := b.folder(p)
	return err == nil
}

// Replace overwrites one file. The caller must know it is the version the
// person has open.
func (b *Browser) Replace(ctx context.Context, p string, body io.Reader) error {
	clean, err := b.folder(p)
	if err != nil {
		return err
	}
	if strings.Count(clean, "/") < 2 {
		return ErrBadName // one of the three folders, not a file
	}
	if err := b.c.Put(ctx, clean, body); err != nil {
		return err
	}
	b.touch(clean)
	return nil
}

// SaveCopy writes body next to p as "name (2).ext", never under p's own name.
// If that folder is gone, or the person may no longer use it, the copy goes to
// their own folder, so work is never lost. It returns where it was saved.
func (b *Browser) SaveCopy(ctx context.Context, p string, body io.Reader) (string, error) {
	name := path.Base(p)
	if err := ValidName(name); err != nil {
		return "", err
	}
	dir := "/" + b.self
	if clean, err := b.folder(path.Dir(p)); err == nil {
		switch e, err := b.c.Stat(ctx, clean); {
		case err == nil && e.Dir:
			dir = clean
		case err != nil && !errors.Is(err, webdavfs.ErrMissing):
			return "", err // the share is unreachable: try again later, don't move the file
		}
	}
	for n := 2; n < 1000; n++ {
		target := dir + "/" + numbered(name, n)
		taken, err := b.c.Exists(ctx, target)
		if err != nil {
			return "", err
		}
		if taken {
			continue
		}
		if err := b.c.Put(ctx, target, body); err != nil {
			return "", err
		}
		b.touch(target)
		return target, nil
	}
	return "", webdavfs.ErrExists
}

// NewDocument creates a blank docx, xlsx or pptx in dir without overwriting,
// and returns its path.
func (b *Browser) NewDocument(ctx context.Context, dir, kind, name string) (string, error) {
	if kind != "docx" && kind != "xlsx" && kind != "pptx" {
		return "", ErrBadName
	}
	if !strings.HasSuffix(strings.ToLower(name), "."+kind) {
		name += "." + kind
	}
	clean, err := b.folder(dir)
	if err != nil {
		return "", err
	}
	blank, err := blanks.ReadFile("blank/blank." + kind)
	if err != nil {
		return "", err
	}
	saved, err := b.Upload(ctx, clean, name, bytes.NewReader(blank))
	if err != nil {
		return "", err
	}
	return clean + "/" + saved, nil
}
