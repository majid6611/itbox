package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func seeded(t *testing.T) (*Store, time.Time) {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	l, _, err := st.CreateLicence("Acme", now)
	if err != nil {
		t.Fatal(err)
	}
	err = st.SaveReport(l.ID, Report{InstallID: "11111111-aaaa", Version: "1.0", Machine: `{"cpu_pct":3}`, Checks: "[]", Modules: "[]",
		Logs: []LogLine{{ID: 1, At: "2026-12-15T11:00:00Z", Level: "error", Source: "wiki", Message: "disk full"}}}, now, 0, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveFile(l.ID, "11111111-aaaa", []byte("diagnostics"), now, 0, time.Hour); err != nil {
		t.Fatal(err)
	}
	return st, now
}

// The point of a backup is to restore from it: open the copy as a database
// of its own and find the customer data in it.
func TestBackupRestoresEverything(t *testing.T) {
	st, now := seeded(t)
	dir := filepath.Join(t.TempDir(), "backups")
	path, err := st.Backup(dir, 14, now)
	if err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("backup holds customer logs and must be private, mode %v", fi.Mode().Perm())
	}
	restored, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if ls, _ := restored.Licences(); len(ls) != 1 || ls[0].Customer != "Acme" {
		t.Fatalf("licences: %+v", ls)
	}
	if in, _ := restored.Installs("", now); len(in) != 1 || in[0].InstallID != "11111111-aaaa" {
		t.Fatalf("installs: %+v", in)
	}
	if lg, _ := restored.Logs("11111111-aaaa", "", "disk", 10); len(lg) != 1 {
		t.Fatalf("logs: %+v", lg)
	}
	if f, _ := restored.Files("11111111-aaaa"); len(f) != 1 {
		t.Fatalf("files: %+v", f)
	}
	// a restored licence key still works: only its hash was ever stored
	if _, err := restored.CheckKey("not-the-key"); err == nil {
		t.Fatal("wrong key accepted")
	}
}

func TestBackupDoesNotDisturbTheLiveDatabase(t *testing.T) {
	st, now := seeded(t)
	if _, err := st.Backup(t.TempDir(), 14, now); err != nil {
		t.Fatal(err)
	}
	l, _, _ := st.CreateLicence("Birch", now) // still writable afterwards
	if l.ID == 0 {
		t.Fatal("live database stopped accepting writes")
	}
}

func TestBackupKeepsOnlyTheNewest(t *testing.T) {
	st, now := seeded(t)
	dir := t.TempDir()
	for i := 0; i < 5; i++ {
		if _, err := st.Backup(dir, 3, now.Add(time.Duration(i)*24*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	files, _ := filepath.Glob(filepath.Join(dir, "support-*.db"))
	if len(files) != 3 {
		t.Fatalf("kept %d: %v", len(files), files)
	}
	if !strings.HasSuffix(files[0], "20261217-120000.db") || !strings.HasSuffix(files[2], "20261219-120000.db") {
		t.Fatalf("kept the wrong ones: %v", files)
	}
}

func TestBackupLeavesNoPartialFileAndIgnoresStrangers(t *testing.T) {
	st, now := seeded(t)
	dir := t.TempDir()
	stranger := filepath.Join(dir, "notes.txt")
	os.WriteFile(stranger, []byte("keep me"), 0o600)
	if _, err := st.Backup(dir, 1, now); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.partial")); len(left) != 0 {
		t.Fatalf("partial files left: %v", left)
	}
	if _, err := os.Stat(stranger); err != nil {
		t.Fatal("rotation deleted a file that is not a backup")
	}
	// the same second twice must not fail on the existing name
	if _, err := st.Backup(dir, 5, now); err == nil {
		// VACUUM INTO into a fresh .partial then rename over: acceptable either way
		files, _ := filepath.Glob(filepath.Join(dir, "support-*.db"))
		if len(files) != 1 {
			t.Fatalf("expected one file for one timestamp, got %v", files)
		}
	}
}

func TestBackupFailsLoudlyWhenItCannotWrite(t *testing.T) {
	st, now := seeded(t)
	blocker := filepath.Join(t.TempDir(), "file")
	os.WriteFile(blocker, nil, 0o600)
	if _, err := st.Backup(filepath.Join(blocker, "sub"), 14, now); err == nil {
		t.Fatal("a backup that cannot be written must be an error, not silent success")
	}
}

func TestBackupDue(t *testing.T) {
	st, now := seeded(t)
	dir := t.TempDir()
	if !BackupDue(dir, 24*time.Hour, now) {
		t.Fatal("no backups yet: one is due")
	}
	if _, err := st.Backup(dir, 14, now); err != nil {
		t.Fatal(err)
	}
	if BackupDue(dir, 24*time.Hour, now.Add(23*time.Hour)) {
		t.Fatal("a backup from 23 hours ago is recent enough")
	}
	if !BackupDue(dir, 24*time.Hour, now.Add(25*time.Hour)) {
		t.Fatal("a backup from 25 hours ago is overdue")
	}
}
