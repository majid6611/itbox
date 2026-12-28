package db

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// keepSnapshots is how many safety snapshots stay on disk; older ones are
// pruned so they can't quietly fill the server.
const keepSnapshots = 5

// Snapshot writes a full pg_dump of the database into dir before something
// that could lose data (a schema migration, replacing the database in a
// restore) and returns the file's path. reason becomes part of the file
// name so an admin can tell them apart. The dump is loaded into a throwaway
// database first, and only kept if that works. Callers must treat a failure as
// "don't proceed" — the point is that there is always a way back.
func Snapshot(ctx context.Context, databaseURL, dir, reason string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create snapshot dir: %w", err)
	}
	// Only publish completed dumps. A retry in the same second must never
	// truncate or remove the previous snapshot.
	f, err := os.CreateTemp(dir, time.Now().UTC().Format("20060102-150405.000000000")+"-"+reason+"-*.partial")
	if err != nil {
		return "", fmt.Errorf("create snapshot: %w", err)
	}
	defer os.Remove(f.Name())
	if err := f.Close(); err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, "pg_dump", "-Fc", "--no-owner", "--no-privileges", "-f", f.Name(), databaseURL)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("pg_dump: %w: %s", err, strings.TrimSpace(string(out)))
	}
	if err := verify(ctx, databaseURL, f.Name()); err != nil {
		return "", fmt.Errorf("the database copy failed its test restore: %w", err)
	}
	log.Printf("snapshot %s: tested, it restores", reason)
	path := strings.TrimSuffix(f.Name(), ".partial") + ".dump"
	if err := os.Rename(f.Name(), path); err != nil {
		return "", fmt.Errorf("publish snapshot: %w", err)
	}
	pruneSnapshots(dir)
	return path, nil
}

// Include older timestamped snapshots, but leave other dumps alone.
var snapshotName = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}([.][0-9]{9})?-before-(upgrade|restore|update-.+)(-[0-9]+)?[.]dump$`)

func pruneSnapshots(dir string) {
	entries, err := os.ReadDir(dir) // sorted by timestamp prefix
	if err != nil {
		return
	}
	kept := 0
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.Type().IsRegular() && snapshotName.MatchString(e.Name()) {
			kept++
			if kept > keepSnapshots {
				os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
}
