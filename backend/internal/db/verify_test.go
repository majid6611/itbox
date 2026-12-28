package db

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestASnapshotIsLoadedBeforeItCounts(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if _, err := exec.LookPath("pg_dump"); url == "" || err != nil {
		t.Skip("needs TEST_DATABASE_URL and pg_dump")
	}
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "DROP TABLE IF EXISTS verify_me; CREATE TABLE verify_me AS SELECT repeat('x', 100) AS v FROM generate_series(1, 5000)"); err != nil {
		t.Fatal(err)
	}
	defer conn.Exec(ctx, "DROP TABLE verify_me")

	path, err := Snapshot(ctx, url, t.TempDir(), "before-upgrade")
	if err != nil {
		t.Fatal(err)
	}
	whole, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, whole[:len(whole)*2/3], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := verifyDump(ctx, url, path); err == nil {
		t.Error("a cut-off dump passed")
	}
	var left int
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM pg_database WHERE datname = $1", testDB).Scan(&left); err != nil || left != 0 {
		t.Errorf("test databases left behind: %d %v", left, err)
	}
}

func TestACutOffArchiveIsFound(t *testing.T) {
	var buf bytes.Buffer
	zipped := gzip.NewWriter(&buf)
	w := tar.NewWriter(zipped)
	body := bytes.Repeat([]byte("data "), 10000)
	w.WriteHeader(&tar.Header{Name: "file", Mode: 0o600, Size: int64(len(body))})
	w.Write(body)
	w.Close()
	zipped.Close()

	path := filepath.Join(t.TempDir(), "a.tar.gz")
	os.WriteFile(path, buf.Bytes(), 0o600)
	if err := VerifyArchive(path); err != nil {
		t.Fatalf("a good archive failed: %v", err)
	}
	for _, n := range []int{buf.Len() - 1, buf.Len() / 2, 0} {
		os.WriteFile(path, buf.Bytes()[:n], 0o600)
		if VerifyArchive(path) == nil {
			t.Errorf("an archive cut to %d bytes passed", n)
		}
	}
}
