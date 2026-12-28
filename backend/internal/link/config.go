// Package link joins the main server to its workers: a WireGuard interface and
// a gate in front of the database. It runs as its own service (`server link`),
// so a problem with it never stops the platform.
package link

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	// The link's own network. MainIP is the main server; worker n is .(n+1).
	MainIP    = "10.77.0.1"
	Port      = 51871 // WireGuard, UDP, on both ends
	DBPort    = 5432  // the gate, on MainIP
	LocalDB   = "127.0.0.1:54329"
	Interface = "itbox0"
)

// Peer is one worker.
type Peer struct {
	PublicKey string   `json:"public_key"`
	Endpoint  string   `json:"endpoint"` // its address on the office network
	IP        string   `json:"ip"`       // its address on the link
	Logins    []string `json:"logins"`   // database logins its modules may use
}

// Config is what the platform writes and the link service applies.
type Config struct {
	PrivateKey string `json:"private_key"`
	Peers      []Peer `json:"peers"`
}

func path(dir string) string { return filepath.Join(dir, "link.json") }

// Read returns an empty Config when there is none yet.
func Read(dir string) (Config, error) {
	var c Config
	raw, err := os.ReadFile(path(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(raw, &c)
}

// Write replaces the file in one step, so it is never read half-written.
func Write(dir string, c Config) error {
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp := path(dir) + ".new"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path(dir))
}
