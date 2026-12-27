package modules

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"it-platform/backend/internal/db"
	"it-platform/backend/internal/proxy"
	"it-platform/backend/internal/testdb"
)

type quietNginx struct{}

func (quietNginx) ReloadNginx(context.Context, string) error { return nil }

func accessManager(t *testing.T) (*Manager, string) {
	t.Helper()
	ctx, pool := t.Context(), testdb.New(t)
	if err := db.Migrate(ctx, pool, "", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for id, extra := range map[string]string{
		"chat":  "path_routes:\n  - {path: /api/portal/chat, service: chat, port: 8080}\n",
		"tasks": "path_routes:\n  - {path: /api/portal/tasks, service: app, port: 8080}\n  - {path: /api/tasks, service: app, port: 8080}\n",
	} {
		if err := os.MkdirAll(filepath.Join(dir, id), 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := "id: " + id + "\nname: " + id + "\nversion: '1'\ncompose_file: compose.yaml\n" + extra
		if err := os.WriteFile(filepath.Join(dir, id, "manifest.yaml"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	reg, err := NewRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	conf := t.TempDir()
	m, err := NewManager(ctx, reg, nil, proxy.NewManager(quietNginx{}, conf, "edge"), pool, t.TempDir(), "example.test", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	return m, conf
}

func TestRouteTargetsAccess(t *testing.T) {
	m, _ := accessManager(t)
	for id, want := range map[string]string{
		"fileshare-webdav": "fileshare-webdav", "calendar-radicale": "calendar-radicale", "contacts-radicale": "contacts-radicale",
		"video-jitsi": "", "voip": "", "vpn-netbird": "",
	} {
		targets, err := m.routeTargets(t.Context(), id, []Route{{Service: "web", Port: 80}, {Name: "extra", Service: "web", Port: 80}}, false)
		if err != nil {
			t.Fatal(err)
		}
		if targets[0].Access != want || targets[1].Access != "" {
			t.Errorf("%s: %q %q", id, targets[0].Access, targets[1].Access)
		}
	}
	got := m.pathRouteTargets("chat", []PathRoute{{Path: "/api/portal/chat"}, {Path: "/api/chat"}})
	if got[0].Access != "chat" || got[1].Access != "" {
		t.Errorf("chat: %+v", got)
	}
	if got := m.pathRouteTargets("voip", []PathRoute{{Path: "/api/portal/voip"}}); got[0].Access != "" {
		t.Errorf("voip: %+v", got)
	}
}

// An upgraded install gains the check at start, without reinstalling anything.
func TestApplyHTTPSRewritesPathRoutes(t *testing.T) {
	m, conf := accessManager(t)
	if _, err := m.db.Exec(t.Context(), `INSERT INTO installed_modules (module_id, status, config) VALUES ('tasks', 'running', '{}')`); err != nil {
		t.Fatal(err)
	}
	if err := m.ApplyHTTPS(t.Context()); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(conf, "paths", "tasks.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "auth_request /_access/api/portal/tasks;") {
		t.Fatal(string(b))
	}
}

// One module that can't be routed must not leave the rest without the check,
// and a module shown as failed may still be running behind its old address.
func TestApplyHTTPSCoversEveryModuleDespiteFailures(t *testing.T) {
	m, conf := accessManager(t)
	for id, status := range map[string]string{"chat": "running", "tasks": "error"} {
		if _, err := m.db.Exec(t.Context(), `INSERT INTO installed_modules (module_id, status, config) VALUES ($1, $2, '{}')`, id, status); err != nil {
			t.Fatal(err)
		}
	}
	paths := filepath.Join(conf, "paths")
	// chat (first in order) can't be written; tasks has an old, unchecked file.
	if err := os.MkdirAll(filepath.Join(paths, "chat.conf"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths, "tasks.conf"), []byte("# old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.ApplyHTTPS(t.Context()); err == nil {
		t.Fatal("the failure must still be reported")
	}
	b, err := os.ReadFile(filepath.Join(paths, "tasks.conf"))
	if err != nil || !strings.Contains(string(b), "auth_request ") {
		t.Fatal(string(b), err)
	}
}

func TestApplyHTTPSLeavesFailedModulesWithoutRoutesAlone(t *testing.T) {
	m, conf := accessManager(t)
	if _, err := m.db.Exec(t.Context(), `INSERT INTO installed_modules (module_id, status, config) VALUES ('tasks', 'error', '{}')`); err != nil {
		t.Fatal(err)
	}
	if err := m.ApplyHTTPS(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(conf, "paths", "tasks.conf")); !os.IsNotExist(err) {
		t.Fatal("a failed install gained an address", err)
	}
}
