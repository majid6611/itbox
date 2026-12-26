package filebrowser

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"it-platform/backend/internal/webdavfs"
)

func read(t *testing.T, b *Browser, p string) string {
	t.Helper()
	rc, _, _, err := b.Open(ctx, p)
	if err != nil {
		t.Fatalf("open %s: %v", p, err)
	}
	defer rc.Close()
	data, _ := io.ReadAll(rc)
	return string(data)
}

func TestSaveCopyNeverUsesTheOriginalName(t *testing.T) {
	b, srv, _ := setup(t, "alice", "sales")
	srv.Put("/alice/a.docx", []byte("original"))
	first, err := b.SaveCopy(ctx, "/alice/a.docx", strings.NewReader("one"))
	if err != nil || first != "/alice/a (2).docx" {
		t.Fatalf("first copy = %q, %v", first, err)
	}
	if got := read(t, b, "/alice/a.docx"); got != "original" {
		t.Errorf("original changed to %q", got)
	}
	second, err := b.SaveCopy(ctx, "/alice/a.docx", strings.NewReader("two"))
	if err != nil || second != "/alice/a (3).docx" {
		t.Fatalf("second copy = %q, %v", second, err)
	}
	if err := removeAll(srv, "/alice/a.docx"); err != nil {
		t.Fatal(err)
	}
	gone, err := b.SaveCopy(ctx, "/alice/a.docx", strings.NewReader("three"))
	if err != nil || gone == "/alice/a.docx" {
		t.Errorf("a deleted file must not be recreated: %q, %v", gone, err)
	}
}

func TestSaveCopyFallsBackToOwnFolder(t *testing.T) {
	b, srv, _ := setup(t, "alice", "sales")
	for _, p := range []string{"/alice/gone/x.docx", "/hr/x.docx"} {
		got, err := b.SaveCopy(ctx, p, strings.NewReader("data"))
		if err != nil || !strings.HasPrefix(got, "/alice/x (") {
			t.Errorf("%s: saved as %q, %v", p, got, err)
		}
	}
	_ = srv
}

func TestReplaceRefusesOtherPeoplesFolders(t *testing.T) {
	b, srv, _ := setup(t, "alice", "sales")
	srv.Put("/bob/x.docx", []byte("bob's"))
	if err := b.Replace(ctx, "/bob/x.docx", strings.NewReader("no")); !errors.Is(err, webdavfs.ErrNotAllowed) {
		t.Errorf("err = %v", err)
	}
	if err := b.Replace(ctx, "/alice", strings.NewReader("no")); err == nil {
		t.Error("a top folder is not a file")
	}
	if _, _, err := b.Stat(ctx, "/bob/x.docx"); !errors.Is(err, webdavfs.ErrNotAllowed) {
		t.Errorf("stat err = %v", err)
	}
	if _, _, err := b.Stat(ctx, "/alice"); !errors.Is(err, webdavfs.ErrMissing) {
		t.Errorf("stat of a folder = %v", err)
	}
}

func TestOddNames(t *testing.T) {
	b, srv, _ := setup(t, "alice", "sales")
	name := "/sales/گزارش #1 50% & more.docx"
	srv.Put(name, []byte("v1"))
	clean, e, err := b.Stat(ctx, strings.TrimPrefix(name, "/"))
	if err != nil || clean != name || e.Size != 2 {
		t.Fatalf("stat = %q %+v %v", clean, e, err)
	}
	if err := b.Replace(ctx, name, strings.NewReader("v2")); err != nil || read(t, b, name) != "v2" {
		t.Fatalf("replace: %v", err)
	}
	cp, err := b.SaveCopy(ctx, name, strings.NewReader("v3"))
	if err != nil || cp != "/sales/گزارش #1 50% & more (2).docx" || read(t, b, cp) != "v3" {
		t.Errorf("copy = %q, %v", cp, err)
	}
}

func TestNewDocument(t *testing.T) {
	b, _, _ := setup(t, "alice", "sales")
	for kind, part := range map[string]string{"docx": "word/styles.xml", "xlsx": "xl/styles.xml", "pptx": "ppt/theme/theme1.xml"} {
		first, err := b.NewDocument(ctx, "alice", kind, "Report")
		if err != nil || first != "/alice/Report."+kind {
			t.Fatalf("%s: %q, %v", kind, first, err)
		}
		second, err := b.NewDocument(ctx, "alice", kind, "Report."+kind)
		if err != nil || second != "/alice/Report (2)."+kind {
			t.Fatalf("%s again: %q, %v", kind, second, err)
		}
		data := []byte(read(t, b, first))
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatalf("%s is not an office file: %v", kind, err)
		}
		f, err := z.Open(part)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		xml, _ := io.ReadAll(f)
		if !bytes.Contains(xml, []byte("Arial")) || bytes.Contains(xml, []byte("Calibri")) {
			t.Errorf("%s: the default font must be Arial", kind)
		}
	}
	if _, err := b.NewDocument(ctx, "alice", "exe", "x"); !errors.Is(err, ErrBadName) {
		t.Errorf("unknown kind: %v", err)
	}
	if _, err := b.NewDocument(ctx, "bob", "docx", "x"); !errors.Is(err, webdavfs.ErrNotAllowed) {
		t.Errorf("other folder: %v", err)
	}
	if _, err := b.NewDocument(ctx, "alice", "docx", "a/b"); !errors.Is(err, ErrBadName) {
		t.Errorf("bad name: %v", err)
	}
}

func TestOwnOnly(t *testing.T) {
	b, _, _ := setup(t, "alice", "sales")
	own := b.OwnOnly()
	for p, want := range map[string]bool{"/alice/a.docx": true, "/sales/a.docx": false, "/shared/a.docx": false} {
		if own.CanReach(p) != want {
			t.Errorf("CanReach(%s) = %v", p, !want)
		}
	}
	if !b.CanReach("/sales/a.docx") || b.CanReach("/bob/a.docx") {
		t.Error("the original browser must be unchanged")
	}
}
