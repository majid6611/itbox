package office

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"it-platform/backend/internal/db"
	"it-platform/backend/internal/filebrowser"
	"it-platform/backend/internal/testdb"
	"it-platform/backend/internal/webdavfs"
	"it-platform/backend/internal/webdavfs/fakedav"
)

type fixture struct {
	t     *testing.T
	ctx   context.Context
	store *Store
	b     *filebrowser.Browser
	dav   *fakedav.Server
}

func setup(t *testing.T) *fixture {
	t.Helper()
	ctx, pool := t.Context(), testdb.New(t)
	if err := db.Migrate(ctx, pool, "", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	dav := fakedav.New()
	t.Cleanup(dav.Close)
	dav.Dir("/alice")
	dav.PutAt("/alice/a.docx", []byte("v1"), time.Now().Add(-time.Hour))
	b := filebrowser.New(webdavfs.NewClient(dav.URL, "admin", "pw"), "alice", nil, filebrowser.NewIndex())
	return &fixture{t: t, ctx: ctx, store: NewStore(pool), b: b, dav: dav}
}

func (f *fixture) open(p string) Session {
	f.t.Helper()
	clean, e, err := f.b.Stat(f.ctx, p)
	if err != nil {
		f.t.Fatal(err)
	}
	s, err := f.store.Open(f.ctx, clean, e.Size, e.Modified)
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

func (f *fixture) save(key, body string) string {
	f.t.Helper()
	target, err := f.store.Save(f.ctx, f.b, key, strings.NewReader(body))
	if err != nil {
		f.t.Fatal(err)
	}
	return target
}

func (f *fixture) read(p string) string {
	f.t.Helper()
	rc, _, _, err := f.b.Open(f.ctx, p)
	if err != nil {
		f.t.Fatalf("open %s: %v", p, err)
	}
	defer rc.Close()
	data, _ := io.ReadAll(rc)
	return string(data)
}

func TestOpenJoinsAfterSave(t *testing.T) {
	f := setup(t)
	first := f.open("/alice/a.docx")
	if first.Key == "" || f.open("/alice/a.docx").Key != first.Key {
		t.Fatal("two people opening one file must share a key")
	}
	f.save(first.Key, "version two")
	if f.open("/alice/a.docx").Key != first.Key {
		t.Error("after Ctrl+S a newcomer must still join the open session")
	}
}

func TestSaveReplacesUnchanged(t *testing.T) {
	f := setup(t)
	s := f.open("/alice/a.docx")
	for _, body := range []string{"two", "three!"} {
		if got := f.save(s.Key, body); got != "/alice/a.docx" || f.read(got) != body {
			t.Fatalf("saved to %q", got)
		}
	}
}

func TestSaveCopiesWhenChangedOutside(t *testing.T) {
	for name, outside := range map[string]func(f *fixture){
		"rewritten": func(f *fixture) { f.dav.Put("/alice/a.docx", []byte("from the mapped drive")) },
		"deleted": func(f *fixture) {
			if err := f.b.Delete(f.ctx, "/alice/a.docx"); err != nil {
				f.t.Fatal(err)
			}
		},
		"renamed": func(f *fixture) {
			if err := f.b.Rename(f.ctx, "/alice/a.docx", "b.docx"); err != nil {
				f.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			s := f.open("/alice/a.docx")
			outside(f)
			cp := f.save(s.Key, "from the editor")
			if cp != "/alice/a (2).docx" || f.read(cp) != "from the editor" {
				t.Fatalf("copy = %q", cp)
			}
			if name == "rewritten" && f.read("/alice/a.docx") != "from the mapped drive" {
				t.Error("the outside version was overwritten")
			}
			if name != "rewritten" {
				if _, _, err := f.b.Stat(f.ctx, "/alice/a.docx"); !errors.Is(err, webdavfs.ErrMissing) {
					t.Errorf("the original must not come back: %v", err)
				}
			}
			if again := f.save(s.Key, "more work"); again != cp || f.read(cp) != "more work" {
				t.Errorf("second save went to %q", again)
			}
		})
	}
}

func TestSaveFailsWhileShareIsDown(t *testing.T) {
	f := setup(t)
	s := f.open("/alice/a.docx")
	f.dav.Close()
	if _, err := f.store.Save(f.ctx, f.b, s.Key, strings.NewReader("x")); err == nil {
		t.Fatal("a save that reached nothing must fail")
	}
}

func TestCloseForgets(t *testing.T) {
	f := setup(t)
	s := f.open("/alice/a.docx")
	if err := f.store.Close(f.ctx, s.Key); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Get(f.ctx, s.Key); !errors.Is(err, ErrNoSession) {
		t.Errorf("get after close = %v", err)
	}
	if f.open("/alice/a.docx").Key == s.Key {
		t.Error("a closed key must not be used again")
	}
}
