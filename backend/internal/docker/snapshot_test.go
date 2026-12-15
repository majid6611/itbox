package docker

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestVolumeSnapshotPublication(t *testing.T) {
	bin := t.TempDir()
	dir := t.TempDir()
	// Simulate a Docker stream that can fail after writing some data.
	stub := `#!/bin/sh
if [ "$1" = volume ]; then
  [ "$5" != missing ]
  exit $?
fi
printf '%s' "$4"
[ "$4" != interrupted:/data:ro ]
`
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	client := NewClient()
	ctx := t.Context()
	path := filepath.Join(dir, "copy.tar.gz")
	if err := client.TarVolumeToFile(ctx, "original", path); err != nil {
		t.Fatal(err)
	}
	if err := client.TarVolumeToFile(ctx, "retry", path); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected collision, got %v", err)
	}
	for _, volume := range []string{"missing", "interrupted"} {
		if err := client.TarVolumeToFile(ctx, volume, filepath.Join(dir, volume+".tar.gz")); err == nil {
			t.Fatalf("published %s", volume)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("unexpected files: %v %v", entries, err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "original:/data:ro" {
		t.Fatalf("lost first snapshot: %q %v", data, err)
	}
}
