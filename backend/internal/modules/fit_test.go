package modules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseMemory(t *testing.T) {
	for in, want := range map[string]int64{"256m": 256 << 20, "1g": 1 << 30, "512MB": 512 << 20, "1.5g": 3 << 29, "": 0, "junk": 0} {
		if got := parseMemory(in); got != want {
			t.Errorf("parseMemory(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestModuleMemoryAddsLongRunningServicesOnly(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "c.yaml"), []byte(`
services:
  a: {restart: unless-stopped, mem_limit: 256m}
  b: {restart: unless-stopped, mem_limit: 1g}
  setup: {restart: "no", mem_limit: 64m}
`), 0o644)
	if got := moduleMemory(&Manifest{Dir: dir, ComposeFile: "c.yaml"}); got != 1280<<20 {
		t.Errorf("got %d MB, want 1280", got/mb)
	}
}

func TestJudge(t *testing.T) {
	const gb = 1 << 30
	cases := []struct {
		name        string
		needs, mem  int64
		disk        int64
		level, text string
	}{
		{"plenty", 512 * mb, 2 * gb, 5 * gb, FitOK, ""},
		{"tight", 512 * mb, 400 * mb, 5 * gb, FitWarn, "may get slow"},
		{"too little", 2 * gb, 500 * mb, 5 * gb, FitBlock, "only 500 MB free"},
		{"no disk", 256 * mb, 2 * gb, 200 * mb, FitBlock, "free disk"},
		{"disk for the module but not the headroom", 256 * mb, 2 * gb, 1200 * mb, FitBlock, "1.5 GB"},
	}
	for _, c := range cases {
		f := judge("Mod", c.needs, 1024*mb, c.mem, c.disk, true, true)
		if f.Level != c.level || !strings.Contains(f.Message, c.text) {
			t.Errorf("%s: got %+v", c.name, f)
		}
	}
	if f := judge("Mod", 2<<30, 1024*mb, 0, 0, false, false); f.Level != FitOK {
		t.Errorf("when the server can't be read, don't block: %+v", f)
	}
}

// Every shipped module should have a memory figure, or the check says nothing.
func TestShippedModulesHaveAMemoryFigure(t *testing.T) {
	dirs, _ := filepath.Glob("../../../modules/*/manifest.yaml")
	for _, f := range dirs {
		m, err := LoadManifest(filepath.Dir(f))
		if err != nil || m.ComposeFile == "" {
			continue
		}
		if moduleMemory(m) == 0 {
			t.Errorf("%s: no mem_limit found", m.ID)
		}
	}
}

// The AI engine's ceiling covers its largest model; installing it only needs
// what the default one takes.
func TestNeedsMemoryReplacesTheCeilings(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "c.yaml"), []byte("services:\n  a: {restart: unless-stopped, mem_limit: 12g}\n"), 0o644)
	m := &Manifest{Dir: dir, ComposeFile: "c.yaml", Name: "AI", NeedsMemoryMB: 4096}
	if got := CheckFit(m).NeedsMB; got != 4096 {
		t.Errorf("got %d MB, want 4096", got)
	}
}
