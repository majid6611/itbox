package filebrowser

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"it-platform/backend/internal/webdavfs"
)

const maxResults = 100

// Index remembers a recent walk of each top-level folder so typing in the
// search box doesn't walk the whole tree on every keystroke. Shared by every
// Browser; a change made through a Browser drops that folder's walk at once.
type Index struct {
	TTL        time.Duration
	MaxDepth   int
	MaxEntries int // per top-level folder
	Now        func() time.Time

	mu     sync.Mutex
	byRoot map[string]*walked
}

type walkedEntry struct {
	path string // no leading slash: "alice/docs/a.txt"
	webdavfs.Entry
}

type walked struct {
	at      time.Time
	entries []walkedEntry
	partial bool
}

func NewIndex() *Index {
	return &Index{TTL: 30 * time.Second, MaxDepth: 8, MaxEntries: 5000, Now: time.Now, byRoot: map[string]*walked{}}
}

func (x *Index) drop(root string) {
	x.mu.Lock()
	delete(x.byRoot, root)
	x.mu.Unlock()
}

func (x *Index) walk(ctx context.Context, c *webdavfs.Client, root string) (*walked, error) {
	x.mu.Lock()
	if w, ok := x.byRoot[root]; ok && x.Now().Sub(w.at) < x.TTL {
		x.mu.Unlock()
		return w, nil
	}
	x.mu.Unlock()

	w := &walked{at: x.Now()}
	type dir struct {
		p     string
		depth int
	}
	queue := []dir{{root, 1}}
	for len(queue) > 0 && !w.partial {
		d := queue[0]
		queue = queue[1:]
		entries, err := c.List(ctx, "/"+d.p)
		if errors.Is(err, webdavfs.ErrMissing) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if len(w.entries) >= x.MaxEntries {
				w.partial = true
				break
			}
			w.entries = append(w.entries, walkedEntry{path: d.p + "/" + e.Name, Entry: e})
			if e.Dir {
				if d.depth >= x.MaxDepth {
					w.partial = true
				} else {
					queue = append(queue, dir{d.p + "/" + e.Name, d.depth + 1})
				}
			}
		}
	}
	x.mu.Lock()
	x.byRoot[root] = w
	x.mu.Unlock()
	return w, nil
}

// Search finds files and folders whose name contains the text (ignoring case)
// in the person's three folders. partial is true when there may be more:
// more than 100 matches, or a folder too big to read completely.
func (b *Browser) Search(ctx context.Context, q string) (results []Item, partial bool, err error) {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return nil, false, ErrBadName
	}
	for _, root := range webdavfs.Roots(b.self, b.groups) {
		w, err := b.idx.walk(ctx, b.c, root)
		if err != nil {
			return nil, false, err
		}
		partial = partial || w.partial
		for _, e := range w.entries {
			if !strings.Contains(strings.ToLower(e.Name), q) {
				continue
			}
			if len(results) == maxResults {
				return results, true, nil
			}
			results = append(results, Item{Name: e.path, Dir: e.Dir, Size: e.Size, Modified: e.Modified})
		}
	}
	return results, partial, nil
}

// Recent returns the newest files (never folders) across the person's three
// folders, newest first, at most n. Names are full paths from the top, like
// search results.
func (b *Browser) Recent(ctx context.Context, n int) ([]Item, error) {
	var files []Item
	for _, root := range webdavfs.Roots(b.self, b.groups) {
		w, err := b.idx.walk(ctx, b.c, root)
		if err != nil {
			return nil, err
		}
		for _, e := range w.entries {
			if !e.Dir {
				files = append(files, Item{Name: e.path, Size: e.Size, Modified: e.Modified})
			}
		}
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].Modified.After(files[j].Modified) })
	if len(files) > n {
		files = files[:n]
	}
	return files, nil
}
