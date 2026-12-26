package filebrowser

import (
	"errors"
	"strings"
	"testing"
	"time"

	"it-platform/backend/internal/webdavfs"
	"it-platform/backend/internal/webdavfs/fakedav"
)

var t0 = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

func at(b *Browser, now time.Time) *Browser { b.now = func() time.Time { return now }; return b }

func trashOf(t *testing.T, b *Browser) []TrashItem {
	t.Helper()
	items, err := b.Trash(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func TestDeleteMovesToTrashAndHidesFromList(t *testing.T) {
	b, srv, idx := setup(t, "alice", "sales")
	at(b, t0)
	srv.Put("/alice/docs/report #1.txt", []byte("hello"))
	if _, _, err := b.Search(ctx, "report"); err != nil { // warm the cache
		t.Fatal(err)
	}
	if err := b.Delete(ctx, "alice/docs/report #1.txt"); err != nil {
		t.Fatal(err)
	}
	if srv.Has("/alice/docs/report #1.txt") {
		t.Error("the file should be gone from its folder")
	}
	if got, _ := b.List(ctx, "alice/docs"); len(got) != 0 {
		t.Errorf("still listed: %v", names(got))
	}
	if got, _, _ := b.Search(ctx, "report"); len(got) != 0 {
		t.Errorf("a deleted file is still found by search: %v", names(got))
	}
	_ = idx
	items := trashOf(t, b)
	if len(items) != 1 || items[0].Name != "report #1.txt" || items[0].From != "alice/docs" || !items[0].Deleted.Equal(t0) || items[0].Size != 5 {
		t.Fatalf("trash = %+v", items)
	}
	if !strings.HasPrefix(items[0].ID, "1797422400-") {
		t.Errorf("id should start with the unix time: %s", items[0].ID)
	}
}

func TestDeleteFolderTakesItsContents(t *testing.T) {
	b, srv, _ := setup(t, "alice", "sales")
	srv.Put("/alice/old/a.txt", []byte("1"))
	srv.Put("/alice/old/deep/b.txt", []byte("2"))
	if err := b.Delete(ctx, "alice/old"); err != nil {
		t.Fatal(err)
	}
	if srv.Has("/alice/old") || srv.Has("/alice/old/deep/b.txt") {
		t.Errorf("folder should be gone: %v", srv.Paths())
	}
	items := trashOf(t, b)
	if len(items) != 1 || !items[0].Dir || items[0].Name != "old" {
		t.Fatalf("trash = %+v", items)
	}
	if _, err := b.Restore(ctx, items[0].ID); err != nil {
		t.Fatal(err)
	}
	if d, _ := srv.Get("/alice/old/deep/b.txt"); string(d) != "2" {
		t.Errorf("contents didn't come back: %v", srv.Paths())
	}
}

func TestDeleteFileNamedLikeTheNote(t *testing.T) {
	b, srv, _ := setup(t, "alice", "sales")
	srv.Put("/alice/from", []byte("mine"))
	srv.Put("/alice/data", []byte("mine too"))
	for _, n := range []string{"alice/from", "alice/data"} {
		if err := b.Delete(ctx, n); err != nil {
			t.Fatalf("%s: %v", n, err)
		}
	}
	if len(trashOf(t, b)) != 2 {
		t.Errorf("both should be in the trash: %+v", trashOf(t, b))
	}
}

func TestRestoreGoesBack(t *testing.T) {
	b, srv, _ := setup(t, "alice", "sales")
	srv.Put("/sales/plans/q1.txt", []byte("plan"))
	if err := b.Delete(ctx, "sales/plans/q1.txt"); err != nil {
		t.Fatal(err)
	}
	id := trashOf(t, b)[0].ID
	to, err := b.Restore(ctx, id)
	if err != nil || to != "sales/plans/q1.txt" {
		t.Fatalf("restored to %q, %v", to, err)
	}
	if d, _ := srv.Get("/sales/plans/q1.txt"); string(d) != "plan" {
		t.Error("file not back in place")
	}
	if len(trashOf(t, b)) != 0 {
		t.Error("the trash entry should be gone after restoring")
	}
}

func TestRestoreNumbersACopyWhenNameTaken(t *testing.T) {
	b, srv, _ := setup(t, "alice", "sales")
	srv.Put("/alice/a.txt", []byte("old"))
	if err := b.Delete(ctx, "alice/a.txt"); err != nil {
		t.Fatal(err)
	}
	srv.Put("/alice/a.txt", []byte("new"))
	to, err := b.Restore(ctx, trashOf(t, b)[0].ID)
	if err != nil || to != "alice/a (2).txt" {
		t.Fatalf("restored to %q, %v", to, err)
	}
	if d, _ := srv.Get("/alice/a.txt"); string(d) != "new" {
		t.Error("the newer file was overwritten")
	}
}

func TestRestoreFallsBackWhenFolderGone(t *testing.T) {
	b, srv, _ := setup(t, "alice", "sales")
	srv.Put("/shared/projects/x.txt", []byte("x"))
	if err := b.Delete(ctx, "shared/projects/x.txt"); err != nil {
		t.Fatal(err)
	}
	if err := removeAll(srv, "/shared/projects"); err != nil {
		t.Fatal(err)
	}
	to, err := b.Restore(ctx, trashOf(t, b)[0].ID)
	if err != nil || to != "alice/x.txt" {
		t.Fatalf("restored to %q, %v", to, err)
	}
}

func TestRestoreFallsBackWhenNoLongerAllowed(t *testing.T) {
	b, srv, idx := setup(t, "alice", "sales")
	srv.Put("/sales/q.txt", []byte("q"))
	if err := b.Delete(ctx, "sales/q.txt"); err != nil {
		t.Fatal(err)
	}
	// Alice moves to another group: she may no longer write to /sales.
	moved := New(webdavfs.NewClient(srv.URL, "admin", "pw"), "alice", only("hr"), idx)
	to, err := moved.Restore(ctx, trashOf(t, moved)[0].ID)
	if err != nil || to != "alice/q.txt" {
		t.Fatalf("restored to %q, %v", to, err)
	}
}

func TestTrashShowsOnlyOwnItems(t *testing.T) {
	alice, srv, idx := setup(t, "alice", "sales")
	srv.Put("/alice/mine.txt", []byte("1"))
	if err := alice.Delete(ctx, "alice/mine.txt"); err != nil {
		t.Fatal(err)
	}
	id := trashOf(t, alice)[0].ID
	bob := New(webdavfs.NewClient(srv.URL, "admin", "pw"), "bob", nil, idx)
	if got, err := bob.Trash(ctx); err != nil || len(got) != 0 {
		t.Errorf("bob sees %+v, %v", got, err)
	}
	if _, err := bob.Restore(ctx, id); !errors.Is(err, webdavfs.ErrMissing) {
		t.Errorf("bob restoring alice's item: %v", err)
	}
	for _, bad := range []string{"../alice/" + id, id + "/data", "", "x", ".."} {
		if _, err := bob.Restore(ctx, bad); !errors.Is(err, webdavfs.ErrNotAllowed) {
			t.Errorf("Restore(%q) = %v", bad, err)
		}
	}
	if len(trashOf(t, alice)) != 1 {
		t.Error("alice's item must survive")
	}
	// the trash itself is not browsable
	if _, err := alice.List(ctx, ".trash/alice"); !errors.Is(err, webdavfs.ErrNotAllowed) {
		t.Errorf("trash folder reachable through List: %v", err)
	}
}

func TestRootFoldersCannotBeDeleted(t *testing.T) {
	b, _, _ := setup(t, "alice", "sales")
	for _, p := range []string{"alice", "sales", "shared"} {
		if err := b.Delete(ctx, p); !errors.Is(err, ErrBadName) {
			t.Errorf("Delete(%q) = %v", p, err)
		}
	}
	for _, p := range []string{"bob/x", "hr/x", "../bob", ".trash/alice"} {
		if err := b.Delete(ctx, p); !errors.Is(err, webdavfs.ErrNotAllowed) {
			t.Errorf("Delete(%q) = %v", p, err)
		}
	}
}

func TestPurgeRemovesOnlyOldItems(t *testing.T) {
	b, srv, _ := setup(t, "alice", "sales")
	c := webdavfs.NewClient(srv.URL, "admin", "pw")
	day := 24 * time.Hour
	srv.Put("/alice/young.txt", []byte("1"))
	srv.Put("/alice/old.txt", []byte("1"))
	at(b, t0.Add(-31*day))
	if err := b.Delete(ctx, "alice/old.txt"); err != nil {
		t.Fatal(err)
	}
	at(b, t0.Add(-29*day))
	if err := b.Delete(ctx, "alice/young.txt"); err != nil {
		t.Fatal(err)
	}
	srv.Dir("/.trash/alice/not-an-id") // malformed names are ignored, not deleted
	removed, err := PurgeTrash(ctx, c, t0, 30*day)
	if err != nil || removed != 1 {
		t.Fatalf("removed %d, %v", removed, err)
	}
	items := trashOf(t, b)
	if len(items) != 1 || items[0].Name != "young.txt" {
		t.Errorf("trash after purge = %+v", items)
	}
	if !srv.Has("/.trash/alice/not-an-id") {
		t.Error("an unrecognised folder must be left alone")
	}
}

func TestPurgeWithNoTrashIsFine(t *testing.T) {
	_, srv, _ := setup(t, "alice", "sales")
	if n, err := PurgeTrash(ctx, webdavfs.NewClient(srv.URL, "admin", "pw"), t0, time.Hour); err != nil || n != 0 {
		t.Errorf("%d, %v", n, err)
	}
	var _ *fakedav.Server = srv
}
