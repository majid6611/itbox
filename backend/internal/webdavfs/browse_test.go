package webdavfs

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"it-platform/backend/internal/webdavfs/fakedav"
)

func newTestClient(t *testing.T) (*Client, *fakedav.Server) {
	t.Helper()
	srv := fakedav.New()
	t.Cleanup(srv.Close)
	return NewClient(srv.URL, "admin", "pw"), srv
}

func TestListParsesFilesAndFolders(t *testing.T) {
	c, srv := newTestClient(t)
	srv.Dir("/alice/docs")
	srv.Put("/alice/a.txt", []byte("hello"))
	got, err := c.List(context.Background(), "/alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("want 2 entries (not the folder itself), got %+v", got)
	}
	byName := map[string]Entry{}
	for _, e := range got {
		byName[e.Name] = e
	}
	if !byName["docs"].Dir || byName["a.txt"].Dir || byName["a.txt"].Size != 5 || byName["a.txt"].Modified.IsZero() {
		t.Errorf("entries parsed wrong: %+v", got)
	}
}

func TestRoundTripAwkwardNames(t *testing.T) {
	c, _ := newTestClient(t)
	ctx := context.Background()
	if err := c.Mkdir(ctx, "/alice"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"my file.txt", "a#b.txt", "what?.txt", "100%.txt", "100%25.txt", "R&D.txt", "café.txt", "no-extension", "a.b.c.txt", "x+y=z.txt", "ünï ¢ödé #?%.bin"} {
		want := []byte("data for " + name)
		if err := c.Put(ctx, "/alice/"+name, bytes.NewReader(want)); err != nil {
			t.Fatalf("put %q: %v", name, err)
		}
		list, err := c.List(ctx, "/alice")
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, e := range list {
			found = found || e.Name == name
		}
		if !found {
			t.Fatalf("%q not listed under its own name: %+v", name, list)
		}
		rc, size, err := c.Open(ctx, "/alice/"+name)
		if err != nil {
			t.Fatalf("open %q: %v", name, err)
		}
		got, _ := io.ReadAll(rc)
		rc.Close()
		if !bytes.Equal(got, want) || size != int64(len(want)) {
			t.Errorf("%q came back as %q (size %d)", name, got, size)
		}
	}
}

func TestMoveRefusesToOverwrite(t *testing.T) {
	c, srv := newTestClient(t)
	srv.Put("/alice/a.txt", []byte("A"))
	srv.Put("/alice/b.txt", []byte("B"))
	err := c.Move(context.Background(), "/alice/a.txt", "/alice/b.txt")
	if !errors.Is(err, ErrExists) {
		t.Fatalf("want ErrExists, got %v", err)
	}
	if b, _ := srv.Get("/alice/b.txt"); string(b) != "B" {
		t.Error("the existing file was overwritten")
	}
	if err := c.Move(context.Background(), "/alice/a.txt", "/alice/c d.txt"); err != nil {
		t.Fatal(err)
	}
	if !srv.Has("/alice/c d.txt") || srv.Has("/alice/a.txt") {
		t.Errorf("move didn't happen: %v", srv.Paths())
	}
}

func TestMissingIsErrMissing(t *testing.T) {
	c, _ := newTestClient(t)
	ctx := context.Background()
	if _, _, err := c.Open(ctx, "/nope/x"); !errors.Is(err, ErrMissing) {
		t.Errorf("Open: %v", err)
	}
	if _, err := c.List(ctx, "/nope"); !errors.Is(err, ErrMissing) {
		t.Errorf("List: %v", err)
	}
	if err := c.Remove(ctx, "/nope"); !errors.Is(err, ErrMissing) {
		t.Errorf("Remove: %v", err)
	}
	if err := c.Put(ctx, "/nope/x", bytes.NewReader(nil)); !errors.Is(err, ErrMissing) {
		t.Errorf("Put into a missing folder: %v", err)
	}
}

func TestMkdirExistsAndRemove(t *testing.T) {
	c, srv := newTestClient(t)
	ctx := context.Background()
	if err := c.Mkdir(ctx, "/alice"); err != nil {
		t.Fatal(err)
	}
	if err := c.Mkdir(ctx, "/alice"); err != nil {
		t.Errorf("making an existing folder is fine: %v", err)
	}
	ok, err := c.Exists(ctx, "/alice")
	if err != nil || !ok {
		t.Errorf("Exists = %v, %v", ok, err)
	}
	srv.Put("/alice/x", []byte("1"))
	if err := c.Remove(ctx, "/alice"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := c.Exists(ctx, "/alice"); ok || srv.Has("/alice/x") {
		t.Error("remove should take the folder and its contents")
	}
}

func TestStatTellsFilesFromFolders(t *testing.T) {
	c, srv := newTestClient(t)
	srv.Dir("/alice/docs")
	srv.Put("/alice/a.txt", []byte("hello"))
	ctx := context.Background()
	if e, err := c.Stat(ctx, "/alice/docs"); err != nil || !e.Dir || e.Name != "docs" {
		t.Errorf("folder: %+v, %v", e, err)
	}
	if e, err := c.Stat(ctx, "/alice/a.txt"); err != nil || e.Dir || e.Size != 5 || e.Name != "a.txt" {
		t.Errorf("file: %+v, %v", e, err)
	}
	if _, err := c.Stat(ctx, "/alice/nope"); !errors.Is(err, ErrMissing) {
		t.Errorf("missing: %v", err)
	}
}
