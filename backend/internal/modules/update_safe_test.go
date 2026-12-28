package modules

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"it-platform/backend/internal/db"
	"it-platform/backend/internal/docker"
	"it-platform/backend/internal/proxy"
	"it-platform/backend/internal/testdb"
)

func fixtureBundle(t *testing.T, manifest string) []byte {
	return fixtureComposeBundle(t, manifest, "services: {}")
}

// extra adds further files, by path inside the bundle.
func fixtureComposeBundle(t *testing.T, manifest, compose string, extra ...map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	files := map[string]string{"manifest.yaml": manifest, "compose.yaml": compose, "new.txt": "new"}
	for _, more := range extra {
		maps.Copy(files, more)
	}
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestBundleValidationAndRollback(t *testing.T) {
	ctx, pool := t.Context(), testdb.New(t)
	if err := db.Migrate(ctx, pool, "", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO installed_modules(module_id,status) VALUES ('demo','running')"); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	dir := filepath.Join(root, "demo")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	const old = "id: demo\nversion: 1.0.0\ncompose_file: compose.yaml\n"
	for name, content := range map[string]string{"manifest.yaml": old, "compose.yaml": "services: {}", "old.txt": "old"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	reg, err := NewRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{proxy: proxy.NewManager(nil, t.TempDir(), "fixture"), db: pool, registry: reg, docker: &docker.Client{}, dataDir: t.TempDir(), SnapshotDir: t.TempDir()}
	checkOld := func() {
		t.Helper()
		cur, ok := reg.Get("demo")
		if !ok || cur.Version != "1.0.0" {
			t.Fatal("lost previous catalog entry")
		}
		if body, err := os.ReadFile(filepath.Join(dir, "manifest.yaml")); err != nil || string(body) != old {
			t.Fatalf("lost old manifest: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "new.txt")); !os.IsNotExist(err) {
			t.Fatal("new files leaked into previous version")
		}
	}
	for _, bad := range []string{"[", "id: wrong\nversion: 2.0.0", "id: demo\nversion: 2.0.0\ncompose_file: missing"} {
		if err := m.applyBundle(ctx, "demo", "2.0.0", fixtureBundle(t, bad)); err == nil {
			t.Fatal("accepted invalid bundle")
		}
		checkOld()
	}
	// Simulate Compose rejecting version 2 and a healthy version 1 restart.
	// The stub is the only executable on PATH, so no host containers run.
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	const stub = `#!/bin/sh
case "$1" in
compose)
  while read -r line; do
    case "$line" in MODULE_VERSION=2.0.0) exit 1;; esac
  done < .env
  exit 0;;
ps) echo fixture;;
inspect) echo '/demo|running|healthy|0|always';;
*) exit 1;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	next := fixtureBundle(t, strings.Replace(old, "1.0.0", "2.0.0", 1))
	err = m.applyBundle(ctx, "demo", "2.0.0", next)
	if err == nil || !strings.Contains(err.Error(), "rolled back to 1.0.0") {
		t.Fatalf("expected healthy rollback, got %v", err)
	}
	checkOld()
	state, _, err := m.GetInstalled(ctx, "demo")
	if err != nil || state.Status != "running" || state.Config["MODULE_VERSION"] != "1.0.0" {
		t.Fatalf("unexpected state after rollback: %+v %v", state, err)
	}

	// Reject both Compose invocations immediately, without touching Docker.
	t.Setenv("PATH", t.TempDir())
	err = m.applyBundle(ctx, "demo", "2.0.0", fixtureBundle(t, strings.Replace(old, "1.0.0", "2.0.0", 1)))
	if err == nil || !strings.Contains(err.Error(), "starting version 1.0.0 again also failed") {
		t.Fatalf("expected rollback restart failure, got %v", err)
	}
	checkOld()
}

func TestStoppedModuleStaysStopped(t *testing.T) {
	ctx, pool := t.Context(), testdb.New(t)
	if err := db.Migrate(ctx, pool, "", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	reg, err := NewRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{proxy: proxy.NewManager(nil, t.TempDir(), "fixture"), db: pool, registry: reg, dataDir: t.TempDir(), SnapshotDir: t.TempDir()}
	install := func(version string) {
		t.Helper()
		bundle := fixtureBundle(t, "id: demo\nversion: "+version+"\ncompose_file: compose.yaml\n")
		if err := m.applyBundle(ctx, "demo", version, bundle); err != nil {
			t.Fatal(err)
		}
	}
	install("1.0.0")
	if _, err := pool.Exec(ctx, "INSERT INTO installed_modules(module_id,status) VALUES ('demo','stopped')"); err != nil {
		t.Fatal(err)
	}
	if err := m.RestoreModule(ctx, "demo", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	install("2.0.0")
	state, _, err := m.GetInstalled(ctx, "demo")
	if err != nil || state.Status != "stopped" || state.Config["MODULE_VERSION"] != "2.0.0" {
		t.Fatalf("expected updated, stopped module: %+v %v", state, err)
	}
}
