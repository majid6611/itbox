package modules

import (
	"os"
	"path/filepath"
	"testing"
)

func TestChangingOneLineOfAModulesSettings(t *testing.T) {
	f := filepath.Join(t.TempDir(), ".env")
	os.WriteFile(f, []byte("A=1\nB=x=y\n"), 0600)
	for _, c := range []struct{ value, want string }{
		{"Asia/Tokyo", "A=1\nB=x=y\nITBOX_TZ=Asia/Tokyo\n"},
		{"Europe/Paris", "A=1\nB=x=y\nITBOX_TZ=Europe/Paris\n"},
		{"", "A=1\nB=x=y\n"},
	} {
		if err := setEnvLine(f, zoneKey, c.value); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(f); string(got) != c.want {
			t.Errorf("value %q: got %q", c.value, got)
		}
	}
	if info, _ := os.Stat(f); info.Mode().Perm() != 0600 {
		t.Errorf("the file holds passwords: mode %v", info.Mode())
	}
}
