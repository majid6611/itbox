package modules

import (
	"context"
	"crypto/rand"
	"fmt"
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

// Exercise the actual Compose project and generated vhosts on a private network.
// No host ports, production containers or shared edge network are involved.
func TestDockerGateway(t *testing.T) {
	if os.Getenv("TEST_DOCKER") == "" {
		t.Skip("TEST_DOCKER not set")
	}
	ctx := t.Context()
	pool := testdb.New(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.Migrate(ctx, pool, "", t.TempDir()))
	id := "gateway-" + strings.ToLower(rand.Text())
	edge := id + "-edge"
	conf := t.TempDir()
	for _, name := range []string{"server-names.conf", "upgrade-map.conf"} {
		body, err := os.ReadFile(filepath.Join("../../../nginx/templates", name+".template"))
		must(err)
		must(os.WriteFile(filepath.Join(conf, name), body, 0644))
	}
	must(os.WriteFile(filepath.Join(conf, "default.conf"), []byte(`
server { listen 80 default_server; location / { return 200 fallback; } }
`), 0644))
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v: %s", args, err, out)
		}
	}
	cleanup := func(args ...string) {
		t.Cleanup(func() {
			c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if out, err := exec.CommandContext(c, "docker", args...).CombinedOutput(); err != nil {
				t.Errorf("%v: %v: %s", args, err, out)
			}
		})
	}
	run("network", "create", "--internal", id)
	cleanup("network", "rm", id)
	run("run", "-d", "--network", id, "--name", edge, "-v", conf+":/etc/nginx/conf.d:ro", "nginx:1.27-alpine")
	cleanup("rm", "-f", edge)
	client := docker.NewClient()
	reg, err := NewRegistry(t.TempDir())
	must(err)
	m, err := NewManager(ctx, reg, client, proxy.NewManager(client, conf, edge), pool, t.TempDir(), "example.test", "", nil)
	must(err)
	m.SnapshotDir = t.TempDir()
	bundle := func(version, alias, command string) []byte {
		manifest := fmt.Sprintf("id: %s\nname: Fixture\nversion: '%s'\ncompose_file: compose.yaml\nroutes:\n  - {name: app, service: web, port: 80}\n", id, version)
		if alias != "" {
			manifest += "  - {name: " + alias + ", service: web, port: 80}\n"
		}
		compose := fmt.Sprintf(`services:
  web:
    image: nginx:1.27-alpine
    restart: unless-stopped
    stop_grace_period: 1s
    command: ["sh", "-c", "echo %s >/usr/share/nginx/html/index.html; %s"]
networks:
  default:
    external: true
    name: %s
`, version, command, id)
		if command == "exit 1" {
			compose = strings.Replace(compose, "restart: unless-stopped", "restart: \"no\"", 1)
		}
		return fixtureComposeBundle(t, manifest, compose)
	}
	const serve = `exec nginx -g 'daemon off;'`
	must(m.applyBundle(ctx, id, "1", bundle("1", "legacy", serve)))
	uninstalled := false
	t.Cleanup(func() {
		if uninstalled {
			return // Uninstall already ran Compose down and removed its working directory.
		}
		c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := client.ComposeDown(c, m.projectDir(id), m.projectName(id)); err != nil {
			t.Error(err)
		}
	})
	must(m.Install(ctx, id, nil))
	for deadline := time.Now().Add(45 * time.Second); ; {
		s, _, err := m.GetInstalled(ctx, id)
		must(err)
		if s.Status == "running" {
			break
		}
		if s.ErrorMessage != nil {
			t.Fatal(*s.ErrorMessage)
		}
		if time.Now().After(deadline) {
			t.Fatal("install timed out")
		}
		time.Sleep(200 * time.Millisecond)
	}
	check := func(alias, want string) {
		t.Helper()
		host := m.Hostname(id, alias)
		for deadline := time.Now().Add(15 * time.Second); ; {
			out, err := exec.CommandContext(ctx, "docker", "exec", edge, "wget", "-T", "2", "-qO-", "--header", "Host: "+host, "http://127.0.0.1/").CombinedOutput()
			if err == nil && strings.TrimSpace(string(out)) == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s wanted %s, got %s (%v)", host, want, out, err)
			}
			time.Sleep(250 * time.Millisecond)
		}
	}
	check("app", "1")
	check("legacy", "1")
	must(m.applyBundle(ctx, id, "2", bundle("2", "", serve)))
	check("app", "2")
	check("legacy", "fallback")
	// A candidate that exits cannot pass health checks. Rollback must still
	// complete even when the candidate's context has expired.
	short, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	err = m.applyBundle(short, id, "3", bundle("3", "candidate", "exit 1"))
	if err == nil || !strings.Contains(err.Error(), "rolled back to 2") {
		t.Fatalf("rollback: %v", err)
	}
	check("app", "2")
	check("candidate", "fallback")
	run("stop", "-t", "1", m.ContainerName(id, "web"))
	m.ReconcileRunning(ctx)
	check("app", "2")
	must(m.Disable(ctx, id))
	m.ReconcileRunning(ctx)
	check("app", "fallback")
	must(m.Enable(ctx, id))
	check("app", "2")
	must(m.Uninstall(ctx, id))
	uninstalled = true
	check("app", "fallback")
}
