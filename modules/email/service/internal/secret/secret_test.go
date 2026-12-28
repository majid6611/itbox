package secret

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSealedValuesComeBackOnlyForTheirOwner(t *testing.T) {
	file := filepath.Join(t.TempDir(), "key")
	box, err := Load(file)
	if err != nil {
		t.Fatal(err)
	}
	sealed := box.Seal("hunter2", "sam")
	if strings.Contains(sealed, "hunter2") {
		t.Fatal("stored in the clear")
	}
	if got, err := box.Open(sealed, "sam"); err != nil || got != "hunter2" {
		t.Fatalf("got %q %v", got, err)
	}
	if _, err := box.Open(sealed, "eve"); err == nil {
		t.Fatal("another person's row opened it")
	}
	// The key survives a restart; a different key opens nothing.
	again, _ := Load(file)
	if got, _ := again.Open(sealed, "sam"); got != "hunter2" {
		t.Fatal("key was not kept")
	}
	other, _ := Load(filepath.Join(t.TempDir(), "key"))
	if _, err := other.Open(sealed, "sam"); err == nil {
		t.Fatal("a new key opened it")
	}
}
