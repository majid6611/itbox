package filebrowser

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"it-platform/backend/internal/webdavfs"
)

// Deleted items live under /.trash/<username>/<id>/ as
//
//	data/<original name>   the item itself (a file, or a folder with everything in it)
//	from                   a one-line note: the folder it came from, e.g. "/alice/docs"
//
// where <id> is "<unix seconds>-<4 hex>". The name sits under data/ so a file
// that happens to be called "from" can never clash with the note.
var trashID = regexp.MustCompile(`^([0-9]{1,12})-[0-9a-f]{4}$`)

// TrashItem is one deleted file or folder waiting in the Trash.
type TrashItem struct {
	ID      string
	Name    string
	Dir     bool
	Size    int64
	Deleted time.Time
	From    string // the folder it was deleted from, in List's path form ("alice/docs")
}

func (b *Browser) trashDir() string { return "/" + webdavfs.TrashFolder + "/" + b.self }

// Delete moves a file or folder to the Trash; nothing is destroyed. The three
// top-level folders can't be deleted.
func (b *Browser) Delete(ctx context.Context, p string) error {
	clean, err := b.folder(p)
	if err != nil {
		return err
	}
	if !strings.Contains(strings.TrimPrefix(clean, "/"), "/") {
		return ErrBadName
	}
	for _, d := range []string{"/" + webdavfs.TrashFolder, b.trashDir()} {
		if err := b.c.Mkdir(ctx, d); err != nil {
			return err
		}
	}
	var dir, id string
	for {
		id = fmt.Sprintf("%d-%04x", b.now().Unix(), rand.IntN(1<<16))
		dir = b.trashDir() + "/" + id
		taken, err := b.c.Exists(ctx, dir)
		if err != nil {
			return err
		}
		if !taken {
			break
		}
	}
	if err := b.c.Mkdir(ctx, dir); err != nil {
		return err
	}
	if err := b.c.Mkdir(ctx, dir+"/data"); err != nil {
		return err
	}
	if err := b.c.Put(ctx, dir+"/from", strings.NewReader(path.Dir(clean))); err != nil {
		return err
	}
	if err := b.c.Move(ctx, clean, dir+"/data/"+path.Base(clean)); err != nil {
		_ = b.c.Remove(ctx, dir) // nothing was moved; don't leave an empty entry behind
		return err
	}
	b.touch(clean)
	return nil
}

func (b *Browser) trashItem(ctx context.Context, id string) (TrashItem, error) {
	m := trashID.FindStringSubmatch(id)
	if m == nil {
		return TrashItem{}, webdavfs.ErrNotAllowed
	}
	secs, _ := strconv.ParseInt(m[1], 10, 64)
	dir := b.trashDir() + "/" + id
	entries, err := b.c.List(ctx, dir+"/data")
	if err != nil {
		return TrashItem{}, err
	}
	if len(entries) != 1 {
		return TrashItem{}, webdavfs.ErrMissing
	}
	it := TrashItem{ID: id, Name: entries[0].Name, Dir: entries[0].Dir, Size: entries[0].Size, Deleted: time.Unix(secs, 0).UTC()}
	if rc, _, err := b.c.Open(ctx, dir+"/from"); err == nil {
		note, _ := io.ReadAll(io.LimitReader(rc, 4096))
		rc.Close()
		it.From = strings.TrimPrefix(string(note), "/")
	}
	return it, nil
}

// Trash lists the person's own deleted items, newest first.
func (b *Browser) Trash(ctx context.Context) ([]TrashItem, error) {
	ids, err := b.c.List(ctx, b.trashDir())
	if errors.Is(err, webdavfs.ErrMissing) {
		return []TrashItem{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []TrashItem{}
	for _, e := range ids {
		it, err := b.trashItem(ctx, e.Name)
		if err != nil {
			continue // not one of ours (or half-written); leave it alone
		}
		out = append(out, it)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Deleted.After(out[j].Deleted) })
	return out, nil
}

// Restore puts an item back where it came from if that folder still exists and
// the person may still write there, otherwise into their own folder. A taken
// name becomes "name (2).ext". It returns where the item ended up.
func (b *Browser) Restore(ctx context.Context, id string) (string, error) {
	it, err := b.trashItem(ctx, id)
	if err != nil {
		return "", err
	}
	target := "/" + b.self
	if clean, err := webdavfs.Resolve(it.From, b.self, b.groups); err == nil && clean != "" {
		if e, err := b.c.Stat(ctx, clean); err == nil && e.Dir {
			target = clean
		}
	}
	if err := b.c.Mkdir(ctx, "/"+b.self); err != nil {
		return "", err
	}
	name := it.Name
	for n := 2; ; n++ {
		taken, err := b.c.Exists(ctx, target+"/"+name)
		if err != nil {
			return "", err
		}
		if !taken {
			break
		}
		if n > 1000 {
			return "", webdavfs.ErrExists
		}
		name = numbered(it.Name, n)
	}
	dir := b.trashDir() + "/" + id
	if err := b.c.Move(ctx, dir+"/data/"+it.Name, target+"/"+name); err != nil {
		return "", err
	}
	_ = b.c.Remove(ctx, dir)
	b.touch(target)
	return strings.TrimPrefix(target+"/"+name, "/"), nil
}

// PurgeTrash permanently removes items deleted more than olderThan ago, for
// everyone. Folders in the trash that aren't named like our entries are left alone.
func PurgeTrash(ctx context.Context, c *webdavfs.Client, now time.Time, olderThan time.Duration) (int, error) {
	root := "/" + webdavfs.TrashFolder
	users, err := c.List(ctx, root)
	if errors.Is(err, webdavfs.ErrMissing) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, u := range users {
		if !u.Dir {
			continue
		}
		ids, err := c.List(ctx, root+"/"+u.Name)
		if err != nil {
			return removed, err
		}
		for _, e := range ids {
			m := trashID.FindStringSubmatch(e.Name)
			if m == nil {
				continue
			}
			secs, _ := strconv.ParseInt(m[1], 10, 64)
			if now.Sub(time.Unix(secs, 0)) <= olderThan {
				continue
			}
			if err := c.Remove(ctx, root+"/"+u.Name+"/"+e.Name); err != nil && !errors.Is(err, webdavfs.ErrMissing) {
				return removed, err
			}
			removed++
		}
	}
	return removed, nil
}
