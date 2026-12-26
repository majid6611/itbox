package api

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"it-platform/backend/internal/docker"
)

type backupFixture struct {
	s     *Server
	env   map[string]string
	name  string // also the network and the volume standing in for the file share
	run   func(args ...string)
	files func(script string)
}

// newBackupFixture starts throwaway S3 storage on its own network.
func newBackupFixture(t *testing.T, ctx context.Context) backupFixture {
	t.Helper()
	if os.Getenv("TEST_DOCKER") == "" {
		t.Skip("TEST_DOCKER not set")
	}
	name := "restore-" + strings.ToLower(rand.Text())
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput(); err != nil {
			t.Fatalf("docker %s: %v: %s", args[0], err, out)
		}
	}
	cleanup := func(args ...string) {
		t.Cleanup(func() {
			c, stop := context.WithTimeout(context.Background(), 20*time.Second)
			defer stop()
			if out, err := exec.CommandContext(c, "docker", args...).CombinedOutput(); err != nil {
				t.Errorf("cleanup: %v: %s", err, out)
			}
		})
	}
	run("network", "create", "--internal", name)
	cleanup("network", "rm", name)
	run("volume", "create", name)
	cleanup("volume", "rm", name)
	run("run", "-d", "--name", name, "--network", name, "--network-alias", "storage", "-e", "MINIO_ROOT_USER=fixture", "-e", "MINIO_ROOT_PASSWORD="+name, "cgr.dev/chainguard/minio@sha256:71674988a1c7ddd5724928633199152b11e4ddefd6c6ce2d60772ff4a8f22ca9", "server", "/tmp/data")
	cleanup("rm", "-fv", name)
	env := map[string]string{
		"RCLONE_CONFIG_BACKUP_TYPE": "s3", "RCLONE_CONFIG_BACKUP_PROVIDER": "Minio",
		"RCLONE_CONFIG_BACKUP_ACCESS_KEY_ID": "fixture", "RCLONE_CONFIG_BACKUP_SECRET_ACCESS_KEY": name,
		"RCLONE_CONFIG_BACKUP_ENDPOINT": "http://storage:9000", "RCLONE_CONFIG_BACKUP_REGION": "us-east-1",
		"RCLONE_RETRIES": "2", "RCLONE_LOW_LEVEL_RETRIES": "2",
	}
	files := func(script string) {
		t.Helper()
		run("run", "--rm", "--network", "none", "-v", name+":/data", "busybox", "sh", "-ec", "cd /data; "+script)
	}
	return backupFixture{s: &Server{Docker: docker.NewClient()}, env: env, name: name, run: run, files: files}
}

func TestDockerFileRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	f := newBackupFixture(t, ctx)
	s, env, name, run, files := f.s, f.env, f.name, f.run, f.files
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const root = "backup:fixture/webdav"
	files(`mkdir -p staff/sub; echo original >"staff/report draft"; echo nested > staff/sub/file; echo old > keep; echo top > rootfile; touch -t 202001010000 keep`)
	backup := func() {
		t.Helper()
		_, err := s.Docker.RunRcloneCopy(ctx, name, false, name, env, "/data", root)
		must(err)
	}
	backup()
	files(`rm -r staff rootfile`)
	backup() // Subsequent backups must retain deleted files.
	files(`echo fresh > keep; echo private > local`)
	restore := func(target string) { t.Helper(); must(s.restoreFiles(ctx, name, name, env, root, target)) }
	restore("staff/report draft")
	files(`test "$(cat 'staff/report draft')" = original; test ! -e staff/sub; test ! -e rootfile`)
	restore("rootfile")
	files(`test "$(cat rootfile)" = top`)
	restore("staff")
	files(`test "$(cat staff/sub/file)" = nested`)
	restore("keep")
	files(`test "$(cat keep)" = fresh; rm -r staff`)
	restore("")
	files(`test "$(cat staff/sub/file)" = nested; test "$(cat keep)" = fresh; test "$(cat local)" = private`)
	if err := s.restoreFiles(ctx, name, name, env, root, "missing"); !errors.Is(err, errBackupEntryMissing) {
		t.Fatalf("missing item: %v", err)
	}
	run("stop", "-t", "1", name)
	if _, err := s.listBackup(ctx, name, env, root, ""); err == nil {
		t.Fatal("unreachable storage appeared empty")
	}
}
