package filebrowser

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"it-platform/backend/internal/webdavfs"
	"it-platform/backend/internal/webdavfs/fakedav"
)

var ctx = context.Background()

// only is the group list of someone in one group, or in none.
func only(group string) []string {
	if group == "" {
		return nil
	}
	return []string{group}
}

func setup(t *testing.T, self, group string) (*Browser, *fakedav.Server, *Index) {
	t.Helper()
	srv := fakedav.New()
	t.Cleanup(srv.Close)
	for _, d := range []string{"/alice", "/bob", "/sales", "/hr", "/shared"} {
		srv.Dir(d)
	}
	idx := NewIndex()
	return New(webdavfs.NewClient(srv.URL, "admin", "pw"), self, only(group), idx), srv, idx
}

func names(items []Item) string {
	var n []string
	for _, i := range items {
		n = append(n, i.Name)
	}
	return strings.Join(n, ",")
}

func TestRootShowsThreeFolders(t *testing.T) {
	b, _, _ := setup(t, "alice", "sales")
	got, err := b.List(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if names(got) != "alice,sales,shared" || got[0].Label != "My files" || got[1].Label != "sales" || got[2].Label != "Shared" || !got[0].Dir {
		t.Errorf("root = %+v", got)
	}
	b2, _, _ := setup(t, "alice", "")
	if got, _ := b2.List(ctx, ""); names(got) != "alice,shared" {
		t.Errorf("no group: %+v", got)
	}
}

func TestListSortsFoldersFirst(t *testing.T) {
	b, srv, _ := setup(t, "alice", "sales")
	srv.Put("/alice/b.txt", []byte("1"))
	srv.Put("/alice/A.txt", []byte("1"))
	srv.Dir("/alice/zeta")
	srv.Dir("/alice/Alpha")
	got, err := b.List(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if names(got) != "Alpha,zeta,A.txt,b.txt" {
		t.Errorf("order = %s", names(got))
	}
}

func TestMissingOwnRootListsEmpty(t *testing.T) {
	b, srv, _ := setup(t, "alice", "sales")
	srv.Calls = nil
	if err := removeAll(srv, "/alice"); err != nil {
		t.Fatal(err)
	}
	got, err := b.List(ctx, "alice")
	if err != nil || len(got) != 0 {
		t.Errorf("a not-yet-created own folder should look empty: %v %v", got, err)
	}
	if _, err := b.List(ctx, "alice/nope"); !errors.Is(err, webdavfs.ErrMissing) {
		t.Errorf("a missing sub-folder is an error: %v", err)
	}
}

func removeAll(srv *fakedav.Server, p string) error {
	return webdavfs.NewClient(srv.URL, "admin", "pw").Remove(ctx, p)
}

func TestOtherUsersFolderIs404(t *testing.T) {
	b, srv, _ := setup(t, "alice", "sales")
	srv.Put("/bob/secret.txt", []byte("x"))
	srv.Put("/hr/payroll.txt", []byte("x"))
	srv.Calls = nil
	for _, p := range []string{"bob", "bob/secret.txt", "hr/payroll.txt", "../bob", "alice/../bob/secret.txt", ".trash"} {
		if _, err := b.List(ctx, p); !errors.Is(err, webdavfs.ErrNotAllowed) {
			t.Errorf("List(%q) = %v", p, err)
		}
		if _, _, _, err := b.Open(ctx, p); !errors.Is(err, webdavfs.ErrNotAllowed) {
			t.Errorf("Open(%q) = %v", p, err)
		}
		if _, err := b.Upload(ctx, p, "x.txt", strings.NewReader("x")); !errors.Is(err, webdavfs.ErrNotAllowed) {
			t.Errorf("Upload(%q) = %v", p, err)
		}
		if err := b.NewFolder(ctx, p, "x"); !errors.Is(err, webdavfs.ErrNotAllowed) {
			t.Errorf("NewFolder(%q) = %v", p, err)
		}
		if err := b.Rename(ctx, p, "x"); !errors.Is(err, webdavfs.ErrNotAllowed) {
			t.Errorf("Rename(%q) = %v", p, err)
		}
	}
	if len(srv.Calls) != 0 {
		t.Errorf("a refused path must never reach WebDAV, but saw %v", srv.Calls)
	}
}

func TestOpenDownloadsAFileButNotAFolder(t *testing.T) {
	b, srv, _ := setup(t, "alice", "sales")
	srv.Put("/alice/my report #1.txt", []byte("hello"))
	srv.Dir("/alice/docs")
	rc, size, name, err := b.Open(ctx, "alice/my report #1.txt")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(rc)
	rc.Close()
	if string(data) != "hello" || size != 5 || name != "my report #1.txt" {
		t.Errorf("got %q %d %q", data, size, name)
	}
	if _, _, _, err := b.Open(ctx, "alice/docs"); !errors.Is(err, webdavfs.ErrMissing) {
		t.Errorf("a folder can't be downloaded: %v", err)
	}
}

func TestUploadSameNameKeepsBoth(t *testing.T) {
	b, srv, _ := setup(t, "alice", "sales")
	for _, c := range []struct{ name, first, second, third string }{
		{"report.pdf", "report.pdf", "report (2).pdf", "report (3).pdf"},
		{"notes", "notes", "notes (2)", "notes (3)"},
		{"a.b.txt", "a.b.txt", "a.b (2).txt", "a.b (3).txt"},
		{".bashrc", ".bashrc", ".bashrc (2)", ".bashrc (3)"},
	} {
		for i, want := range []string{c.first, c.second, c.third} {
			got, err := b.Upload(ctx, "alice", c.name, strings.NewReader(fmt.Sprintf("v%d", i)))
			if err != nil || got != want {
				t.Fatalf("%s upload %d saved as %q, %v; want %q", c.name, i+1, got, err, want)
			}
		}
		if d, _ := srv.Get("/alice/" + c.first); string(d) != "v0" {
			t.Errorf("%s: the original was overwritten (%q)", c.name, d)
		}
	}
}

func TestUploadAwkwardNameKept(t *testing.T) {
	b, srv, _ := setup(t, "alice", "sales")
	name := "R&D #1 100%? café.txt"
	if got, err := b.Upload(ctx, "alice", name, strings.NewReader("x")); err != nil || got != name {
		t.Fatalf("saved as %q, %v", got, err)
	}
	if !srv.Has("/alice/" + name) {
		t.Errorf("not stored under its own name: %v", srv.Paths())
	}
	if _, err := b.Upload(ctx, "", "x.txt", strings.NewReader("x")); err == nil {
		t.Error("nothing can be uploaded into the root itself")
	}
}

func TestValidName(t *testing.T) {
	for _, bad := range []string{"", " ", "   ", ".", "..", "a/b", "a\\b", "a\x00b", "tab\there", strings.Repeat("x", 256)} {
		if !errors.Is(ValidName(bad), ErrBadName) {
			t.Errorf("ValidName(%q) should be refused", bad)
		}
	}
	for _, ok := range []string{"a", "my file.txt", "..x", "x..", "café", "100%", strings.Repeat("x", 255)} {
		if err := ValidName(ok); err != nil {
			t.Errorf("ValidName(%q) = %v", ok, err)
		}
	}
}

func TestNewFolderAndRename(t *testing.T) {
	b, srv, _ := setup(t, "alice", "sales")
	if err := b.NewFolder(ctx, "alice", "2026 plans"); err != nil {
		t.Fatal(err)
	}
	if err := b.NewFolder(ctx, "alice", "2026 plans"); !errors.Is(err, webdavfs.ErrExists) {
		t.Errorf("an existing folder name is refused: %v", err)
	}
	srv.Put("/alice/a.txt", []byte("A"))
	srv.Put("/alice/b.txt", []byte("B"))
	if err := b.Rename(ctx, "alice/a.txt", "b.txt"); !errors.Is(err, webdavfs.ErrExists) {
		t.Errorf("rename onto an existing name must be refused: %v", err)
	}
	if d, _ := srv.Get("/alice/b.txt"); string(d) != "B" {
		t.Error("b.txt was overwritten")
	}
	if err := b.Rename(ctx, "alice/a.txt", "c d.txt"); err != nil || !srv.Has("/alice/c d.txt") {
		t.Errorf("rename: %v %v", err, srv.Paths())
	}
	if err := b.Rename(ctx, "alice/a.txt", "x/y"); !errors.Is(err, ErrBadName) {
		t.Errorf("a name can't carry a slash: %v", err)
	}
}

func TestRootFoldersCannotBeRenamed(t *testing.T) {
	b, _, _ := setup(t, "alice", "sales")
	for _, p := range []string{"alice", "sales", "shared"} {
		if err := b.Rename(ctx, p, "mine"); !errors.Is(err, ErrBadName) {
			t.Errorf("Rename(%q) = %v", p, err)
		}
	}
	if err := b.NewFolder(ctx, "", "mine"); !errors.Is(err, ErrBadName) {
		t.Errorf("no new folders beside the root three: %v", err)
	}
}

func TestSearchIsCaseInsensitiveSubstring(t *testing.T) {
	b, srv, _ := setup(t, "alice", "sales")
	srv.Put("/alice/Budget 2026.xlsx", []byte("1"))
	srv.Put("/shared/docs/old budget.txt", []byte("1"))
	srv.Put("/sales/forecast.txt", []byte("1"))
	got, partial, err := b.Search(ctx, "  BUDG ")
	if err != nil || partial {
		t.Fatal(err, partial)
	}
	if names(got) != "alice/Budget 2026.xlsx,shared/docs/old budget.txt" {
		t.Errorf("results = %s", names(got))
	}
}

func TestSearchStaysInsideAllowedFolders(t *testing.T) {
	b, srv, _ := setup(t, "alice", "sales")
	srv.Put("/bob/secret-plan.txt", []byte("1"))
	srv.Put("/hr/secret-salaries.txt", []byte("1"))
	srv.Put("/alice/secret-mine.txt", []byte("1"))
	got, _, err := b.Search(ctx, "secret")
	if err != nil || names(got) != "alice/secret-mine.txt" {
		t.Errorf("results = %s, %v", names(got), err)
	}
}

func TestSearchCapsAt100AndSaysPartial(t *testing.T) {
	b, srv, _ := setup(t, "alice", "sales")
	for i := 0; i < 120; i++ {
		srv.Put(fmt.Sprintf("/alice/report-%03d.txt", i), []byte("1"))
	}
	got, partial, err := b.Search(ctx, "report")
	if err != nil || len(got) != 100 || !partial {
		t.Errorf("got %d results, partial=%v, %v", len(got), partial, err)
	}
}

func TestSearchWalkCapMarksPartial(t *testing.T) {
	b, srv, idx := setup(t, "alice", "sales")
	idx.MaxEntries = 10
	for i := 0; i < 30; i++ {
		srv.Put(fmt.Sprintf("/alice/f%02d.txt", i), []byte("1"))
	}
	_, partial, err := b.Search(ctx, "f")
	if err != nil || !partial {
		t.Errorf("a walk cut short must say so: partial=%v err=%v", partial, err)
	}
}

func TestSearchRejectsEmptyQuery(t *testing.T) {
	b, _, _ := setup(t, "alice", "sales")
	for _, q := range []string{"", "   "} {
		if _, _, err := b.Search(ctx, q); !errors.Is(err, ErrBadName) {
			t.Errorf("Search(%q) = %v", q, err)
		}
	}
}

func TestMutationDropsSearchCache(t *testing.T) {
	b, srv, _ := setup(t, "alice", "sales")
	srv.Put("/alice/one.txt", []byte("1"))
	if got, _, _ := b.Search(ctx, "txt"); len(got) != 1 {
		t.Fatalf("first search: %v", names(got))
	}
	// A change made through the browser shows up at once, even inside the cache window.
	if _, err := b.Upload(ctx, "alice", "two.txt", bytes.NewReader([]byte("2"))); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := b.Search(ctx, "txt"); len(got) != 2 {
		t.Errorf("after upload: %v", names(got))
	}
	if err := b.Rename(ctx, "alice/two.txt", "three.txt"); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := b.Search(ctx, "two"); len(got) != 0 {
		t.Errorf("after rename the old name is still found: %v", names(got))
	}
}

func TestRecentIsNewestFilesOnlyInAllowedFolders(t *testing.T) {
	b, srv, _ := setup(t, "alice", "sales")
	now := time.Now()
	srv.PutAt("/alice/old.txt", []byte("1"), now.Add(-72*time.Hour))
	srv.PutAt("/shared/docs/new.txt", []byte("1"), now.Add(-1*time.Hour))
	srv.PutAt("/sales/mid.txt", []byte("1"), now.Add(-24*time.Hour))
	srv.PutAt("/bob/secret.txt", []byte("1"), now)
	srv.PutAt("/hr/secret.txt", []byte("1"), now)
	got, err := b.Recent(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if names(got) != "shared/docs/new.txt,sales/mid.txt" {
		t.Errorf("recent = %s", names(got))
	}
	for _, i := range got {
		if i.Dir {
			t.Errorf("folder in recent: %+v", i)
		}
	}
}
