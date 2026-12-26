package api

import (
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"
)

func TestDockerFileVersions(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	testFileVersions(t, ctx, newBackupFixture(t, ctx), "backup:fixture")
}

// An SFTP server moves replaced files differently from S3, and unlike S3 it
// reports an error for a folder that doesn't exist yet.
func TestDockerFileVersionsSFTP(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	f := newBackupFixture(t, ctx)
	server := f.name + "-sftp"
	f.run("run", "-d", "--name", server, "--network", f.name, "--network-alias", "nas", "rclone/rclone:latest",
		"serve", "sftp", "/tmp", "--addr", ":2022", "--user", "bk", "--pass", "Sftp-Pass-1")
	t.Cleanup(func() {
		if out, err := exec.Command("docker", "rm", "-fv", server).CombinedOutput(); err != nil {
			t.Errorf("cleanup: %v: %s", err, out)
		}
	})
	password, err := obscureRclonePassword("Sftp-Pass-1")
	if err != nil {
		t.Fatal(err)
	}
	f.env = map[string]string{
		"RCLONE_CONFIG_BACKUP_TYPE": "sftp", "RCLONE_CONFIG_BACKUP_HOST": "nas", "RCLONE_CONFIG_BACKUP_PORT": "2022",
		"RCLONE_CONFIG_BACKUP_USER": "bk", "RCLONE_CONFIG_BACKUP_PASS": password,
		"RCLONE_RETRIES": "2", "RCLONE_LOW_LEVEL_RETRIES": "2",
	}
	const root = "backup:itbox"
	if _, err := f.s.Docker.Rclone(ctx, f.name, f.env, "mkdir", root); err != nil {
		t.Fatal(err)
	}
	testFileVersions(t, ctx, f, root)
}

func testFileVersions(t *testing.T, ctx context.Context, f backupFixture, root string) {
	t.Helper()
	s, env, name := f.s, f.env, f.name
	day := func(n int) time.Time { return time.Date(2026, 3, n, 12, 0, 0, 0, time.UTC) }
	backup := func(at time.Time) {
		t.Helper()
		if err := s.backupFiles(ctx, name, name, env, root, at); err != nil {
			t.Fatal(err)
		}
	}
	versions := func(target string) []BackupVersion {
		t.Helper()
		got, err := s.listVersions(ctx, name, env, root, target)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	// Names with characters that mean something in an rclone filter.
	const file = "staff/report [v1] {a}*.txt"
	const q = "'staff/report [v1] {a}*.txt'"

	f.files(`mkdir staff; echo good > ` + q + `; echo other > staff/other; echo same > keep; touch -t 202601010000 ` + q + ` staff/other keep`)
	backup(day(1))
	if got := versions(file); len(got) != 1 || got[0].Version != "" || got[0].Size != 5 {
		t.Fatalf("after one backup: %+v", got)
	}

	f.files(`echo RUINED-BY-ACCIDENT > ` + q)
	backup(day(2))
	got := versions(file)
	if len(got) != 2 || got[0].Version != "" || got[1].Version != "20260302T120000Z" || got[1].Size != 5 {
		t.Fatalf("after overwriting: %+v", got)
	}
	if other := versions("keep"); len(other) != 1 {
		t.Fatalf("unchanged file got a version: %+v", other)
	}

	// The older copy comes back beside the current file, which stays.
	restored, err := s.restoreVersion(ctx, name, name, env, root, file, got[1].Version)
	if err != nil {
		t.Fatal(err)
	}
	if want := "staff/report [v1] {a}* (saved 2026-01-01 00-00-00 UTC).txt"; restored != want {
		t.Fatalf("restored as %q, want %q", restored, want)
	}
	f.files(`test "$(cat '` + restored + `')" = good; test "$(cat ` + q + `)" = RUINED-BY-ACCIDENT`)

	// Ruined since the last backup: the backup's own copy is restorable too.
	f.files(`echo again-ruined-later > staff/other`)
	restored, err = s.restoreVersion(ctx, name, name, env, root, "staff/other", "")
	if err != nil {
		t.Fatal(err)
	}
	f.files(`test "$(cat '` + restored + `')" = other; test "$(cat staff/other)" = again-ruined-later`)

	for _, missing := range [][2]string{{file, "20200101T000000Z"}, {"staff/nothing", ""}} {
		if _, err := s.restoreVersion(ctx, name, name, env, root, missing[0], missing[1]); !errors.Is(err, errBackupEntryMissing) {
			t.Fatalf("%v: %v", missing, err)
		}
	}

	// Older copies go after 30 days; the current backup never does.
	backup(day(2).AddDate(0, 0, 29))
	if got := versions(file); len(got) != 2 {
		t.Fatalf("29 days: %+v", got)
	}
	backup(day(2).AddDate(0, 0, 31))
	if got := versions(file); len(got) != 1 || got[0].Version != "" {
		t.Fatalf("31 days: %+v", got)
	}
}
