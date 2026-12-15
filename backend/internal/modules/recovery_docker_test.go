package modules

import (
	"context"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"it-platform/backend/internal/db"
	"it-platform/backend/internal/docker"
	"it-platform/backend/internal/proxy"
	"it-platform/backend/internal/testdb"
)

func TestDockerRecovery(t *testing.T) {
	if os.Getenv("TEST_DOCKER") == "" {
		t.Skip("TEST_DOCKER not set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	pool := testdb.New(t)
	if err := db.Migrate(ctx, pool, "", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	id := "recovery-" + strings.ToLower(rand.Text())
	m := &Manager{proxy: proxy.NewManager(nil, t.TempDir(), "fixture"), db: pool, docker: docker.NewClient(), dataDir: t.TempDir(), registry: &Registry{byID: map[string]*Manifest{id: {ID: id, Name: "Fixture"}}}}
	dir := m.projectDir(id)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const compose = `services:
  fixture:
    image: alpine
    network_mode: none
    restart: "no"
    command: ["sleep", "300"]
    stop_grace_period: 1s
`
	if err := os.WriteFile(filepath.Join(dir, "docker-compose.yaml"), []byte(compose), 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 20*time.Second)
		defer stop()
		if err := m.docker.ComposeDown(cleanup, dir, m.projectName(id)); err != nil {
			t.Error(err)
		}
	})
	if _, err := pool.Exec(ctx, "INSERT INTO installed_modules(module_id,status) VALUES ($1,'running')", id); err != nil {
		t.Fatal(err)
	}
	check := func(want bool) {
		t.Helper()
		m.ReconcileRunning(ctx)
		ok, detail, err := m.Health(ctx, id)
		if err != nil || ok != want {
			t.Fatalf("wanted healthy=%v, got %v: %s %v", want, ok, detail, err)
		}
	}
	check(true)
	stop := func() {
		t.Helper()
		cmd := exec.CommandContext(ctx, "docker", "compose", "-p", m.projectName(id), "stop", "-t", "1")
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v", out, err)
		}
	}
	stop()
	check(true)
	stop()
	if _, err := pool.Exec(ctx, "UPDATE installed_modules SET status='stopped' WHERE module_id=$1", id); err != nil {
		t.Fatal(err)
	}
	check(false)
}
