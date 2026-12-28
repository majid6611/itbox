package api

import (
	"errors"
	"testing"

	"it-platform/backend/internal/db"
	"it-platform/backend/internal/testdb"
)

func TestKeyCanBeTypedBackAsShown(t *testing.T) {
	key := "ABCDEFGHIJKLMNOPQRSTUVWX27"
	shown := formatKey(key)
	if shown != "ABCDE-FGHIJ-KLMNO-PQRST-UVWX2-7" {
		t.Fatal(shown)
	}
	for _, typed := range []string{shown, " abcde fghij klmno pqrst uvwx2 7\n", key} {
		if got, ok := normalizeKey(typed); !ok || got != key {
			t.Errorf("%q: %q %v", typed, got, ok)
		}
	}
	for _, typed := range []string{"", "short", key + "A", "ABCDEFGHIJKLMNOPQRSTUVWX18"} {
		if _, ok := normalizeKey(typed); ok {
			t.Errorf("accepted %q", typed)
		}
	}
}

func TestNoBackupUntilTheKeyIsSaved(t *testing.T) {
	ctx, pool := t.Context(), testdb.New(t)
	if err := db.Migrate(ctx, pool, "", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	s := &Server{DB: pool}
	if _, _, err := s.rcloneRemote(ctx); !errors.Is(err, errNoBackupKey) {
		t.Fatalf("no key yet: %v", err)
	}
	key, saved, err := s.createBackupKey(ctx)
	if err != nil || saved || len(key) != keyLength {
		t.Fatal(key, saved, err)
	}
	if again, _, _ := s.createBackupKey(ctx); again != key {
		t.Error("asking twice made a second key")
	}
	if _, _, err := s.rcloneRemote(ctx); !errors.Is(err, errNoBackupKey) {
		t.Fatalf("shown but not confirmed: %v", err)
	}
	cfg, err := s.getBackupConfig(ctx)
	if err != nil || cfg.Schedule != "daily" || cfg.Destination != "local" {
		t.Errorf("making a key changed the settings: %+v %v", cfg, err)
	}
	if err := s.setBackupKey(ctx, key); err != nil {
		t.Fatal(err)
	}
	// Saving the settings must not drop the key.
	cfg.Schedule = "weekly"
	if err := s.saveBackupConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if got, saved, err := s.backupKey(ctx); err != nil || !saved || got != key {
		t.Fatal(got, saved, err)
	}
}

func TestVaultWrapsTheDestination(t *testing.T) {
	env, root, err := vault(map[string]string{"RCLONE_CONFIG_BACKUP_TYPE": "s3"}, "backup:bucket", "K")
	if err != nil || root != "vault:" || env["RCLONE_CONFIG_VAULT_REMOTE"] != "backup:bucket/encrypted" ||
		env["RCLONE_CONFIG_VAULT_TYPE"] != "crypt" || env["RCLONE_CONFIG_VAULT_PASSWORD"] == "K" {
		t.Fatal(env, root, err)
	}
}

func TestOldBackupsAreRecognised(t *testing.T) {
	dir := func(n string) BackupFileEntry { return BackupFileEntry{Name: n, IsDir: true} }
	for name, c := range map[string]struct {
		top   []BackupFileEntry
		plain bool
	}{
		"empty": {nil, false}, "old": {[]BackupFileEntry{dir("platform"), dir("webdav")}, true},
		"new": {[]BackupFileEntry{dir("encrypted")}, false}, "both": {[]BackupFileEntry{dir("webdav"), dir("encrypted")}, false},
		"other things": {[]BackupFileEntry{dir("photos")}, false},
	} {
		if got := isPlainBackup(c.top); got != c.plain {
			t.Errorf("%s: %v", name, got)
		}
	}
}
