package docker

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestRenderComposePair(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "project")
	src := filepath.Join(root, "compose.yaml")
	render := func(version string) error {
		t.Helper()
		if err := os.WriteFile(src, []byte(version), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := RenderCompose(root, "compose.yaml", dir, map[string]string{"VERSION": version})
		return err
	}
	for _, version := range []string{"first", "second"} {
		if err := render(version); err != nil {
			t.Fatal(err)
		}
		checkPair(t, dir, version)
	}
	if err := os.WriteFile(filepath.Join(dir, "custom"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := render("third"); err == nil {
		t.Fatal("replaced a directory containing unmanaged files")
	}
	checkPair(t, dir, "second")
	if b, err := os.ReadFile(filepath.Join(dir, "custom")); err != nil || string(b) != "keep" {
		t.Fatal("lost extra file")
	}
}

func checkPair(t *testing.T, dir, version string) {
	t.Helper()
	for file, want := range map[string]string{"docker-compose.yaml": version, ".env": "VERSION=" + version + "\n"} {
		b, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil || string(b) != want {
			t.Fatalf("inconsistent %s: got %d bytes, error %v", file, len(b), err)
		}
	}
}

// TEST_SMALL_DISK is a dedicated 1 MiB tmpfs in scripts/test-resource-recovery.sh.
func TestDiskFullDuringRender(t *testing.T) {
	root := os.Getenv("TEST_SMALL_DISK")
	if root == "" {
		t.Skip("use scripts/test-resource-recovery.sh")
	}
	dir := filepath.Join(root, "project")
	src := t.TempDir()
	render := func(compose, version string) error {
		t.Helper()
		if err := os.WriteFile(filepath.Join(src, "compose.yaml"), []byte(compose), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := RenderCompose(src, "compose.yaml", dir, map[string]string{"VERSION": version})
		return err
	}
	if err := render("old", "old"); err != nil {
		t.Fatal(err)
	}
	large := strings.Repeat("x", 2<<20)
	for _, pair := range [][2]string{{large, "new"}, {"new", large}} {
		if err := render(pair[0], pair[1]); !errors.Is(err, syscall.ENOSPC) {
			t.Fatalf("wanted disk full, got %v", err)
		}
		checkPair(t, dir, "old")
	}
	if err := render("new", "new"); err != nil {
		t.Fatal(err)
	}
	checkPair(t, dir, "new")
}

func TestLargeListing(t *testing.T) {
	bin := t.TempDir()
	// A fake CLI streams twice the memory budget of the constrained test.
	stub := `#!/bin/sh
if [ "$1" = "run" ]; then
  /bin/dd if=/dev/zero bs=65536 count=2048 2>/dev/null
fi
`
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	got, err := NewClient().Rclone(t.Context(), "none", nil, "lsjson", "backup:fixture")
	if !errors.Is(err, ErrRcloneOutputLimit) || got != "" {
		t.Fatalf("got %d bytes and %v", len(got), err)
	}
}
