package servers

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"it-platform/backend/internal/db"
	"it-platform/backend/internal/link"
	"it-platform/backend/internal/testdb"
)

var (
	workerKey = base64.StdEncoding.EncodeToString(make([]byte, 32))
	hostKey   = "ssh-ed25519 " + strings.Repeat("A", 68)
)

func TestJoinPlaceAndRemove(t *testing.T) {
	ctx, pool := t.Context(), testdb.New(t)
	if err := db.Migrate(ctx, pool, "", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	// ssh-keygen may not be here; an existing key is reused.
	os.WriteFile(filepath.Join(dir, "ssh_key"), []byte("private"), 0o600)
	os.WriteFile(filepath.Join(dir, "ssh_key.pub"), []byte("ssh-ed25519 AAAA itbox\n"), 0o600)
	s := New(pool, dir)

	for _, bad := range []string{"", "a/b", "x'; drop", strings.Repeat("n", 41)} {
		if _, _, err := s.Add(ctx, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("name %q accepted: %v", bad, err)
		}
	}
	w, token, err := s.Add(ctx, "Phone box")
	if err != nil || w.ID != 1 || w.LinkIP() != "10.77.0.2" {
		t.Fatal(w, err)
	}
	if _, _, err := s.Add(ctx, "Phone box"); !errors.Is(err, ErrInvalid) {
		t.Errorf("same name twice: %v", err)
	}
	if err := s.Publish(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "link.json")); err == nil {
		t.Error("nothing joined, yet a link config was written")
	}

	for name, args := range map[string][4]string{
		"wrong code":   {"nope", workerKey, hostKey, "10.0.0.9"},
		"bad key":      {token, "short", hostKey, "10.0.0.9"},
		"bad host key": {token, workerKey, "ssh-rsa AAAA", "10.0.0.9"},
		"bad address":  {token, workerKey, hostKey, "not-an-ip"},
		"loopback":     {token, workerKey, hostKey, "127.0.0.1"},
	} {
		if _, err := s.Join(ctx, args[0], args[1], args[2], args[3]); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s accepted: %v", name, err)
		}
	}
	if _, err := s.Join(ctx, token, workerKey, hostKey+" root@box", "10.0.0.9"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Join(ctx, token, workerKey, hostKey, "10.0.0.66"); !errors.Is(err, ErrInvalid) {
		t.Errorf("a join code worked twice: %v", err)
	}
	if err := s.Place(ctx, "voip", w.ID); err != nil {
		t.Fatal(err)
	}
	c, err := link.Read(dir)
	if err != nil || len(c.Peers) != 1 || c.Peers[0].IP != "10.77.0.2" || c.Peers[0].Endpoint != "10.0.0.9" ||
		strings.Join(c.Peers[0].Logins, ",") != "itm_voip" || c.PrivateKey == "" {
		t.Fatal(c, err)
	}
	known, _ := os.ReadFile(filepath.Join(dir, "known_hosts"))
	if string(known) != "10.77.0.2 "+hostKey+"\n" {
		t.Errorf("known hosts: %q", known)
	}
	if got, ok, err := s.Of(ctx, "voip"); err != nil || !ok || got.Name != "Phone box" {
		t.Fatal(got, ok, err)
	}
	if err := s.Remove(ctx, w.ID); !errors.Is(err, ErrInvalid) {
		t.Errorf("removed a server with a module on it: %v", err)
	}
	if err := s.Place(ctx, "voip", 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(ctx, w.ID); err != nil {
		t.Fatal(err)
	}
	if c, _ := link.Read(dir); len(c.Peers) != 0 {
		t.Errorf("removed server still linked: %+v", c.Peers)
	}
}

func TestCommandCarriesKeysAndFingerprint(t *testing.T) {
	cmd, err := Command("https://itbox.local/servers", "TOKEN", 1, "10.0.0.5", Keys{Link: "LINK=", SSH: "ssh-ed25519 AAAA itbox"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"'https://itbox.local/api/join/script'", "sha256sum -c", "'TOKEN'", "10.77.0.2", "'10.0.0.5'", "'LINK='", "'ssh-ed25519 AAAA itbox'"} {
		if !strings.Contains(cmd, want) {
			t.Errorf("missing %s in %s", want, cmd)
		}
	}
	for _, bad := range []string{"", "javascript:alert(1)", "http://"} {
		if _, err := Command(bad, "T", 1, "10.0.0.5", Keys{}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
