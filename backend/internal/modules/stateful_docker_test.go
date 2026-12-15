package modules

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"it-platform/backend/internal/db"
	"it-platform/backend/internal/docker"
	"it-platform/backend/internal/proxy"
)

// Only run via scripts/test-stateful-updates.sh. No connection to TEST_DATABASE_URL.
func TestStatefulUpdates(t *testing.T) {
	network := os.Getenv("STATEFUL_NETWORK")
	if network == "" {
		t.Skip("use scripts/test-stateful-updates.sh")
	}
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	url := "postgres://postgres:" + network + "@db:5432/postgres?sslmode=disable"
	pool, err := db.Connect(ctx, strings.Replace(url, "db:5432", os.Getenv("STATEFUL_ADDR"), 1))
	must(err)
	defer pool.Close()
	must(db.Migrate(ctx, pool, "", t.TempDir()))
	_, err = pool.Exec(ctx, "INSERT INTO employee_sessions(token,username,expires_at) VALUES ('fixture','alice',now()+interval '1 hour')")
	must(err)
	for _, kind := range []string{"fileshare-webdav", "wiki"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			id := network + "-" + kind
			reg, err := NewRegistry(t.TempDir())
			must(err)
			client := docker.NewClient()
			m, err := NewManager(ctx, reg, client, proxy.NewManager(client, t.TempDir(), "unused"), pool, t.TempDir(), "example.test", url, nil)
			must(err)
			m.SnapshotDir = t.TempDir()
			dir := filepath.Join("../../../modules", kind)
			manifest, err := LoadManifest(dir)
			must(err)
			raw, err := os.ReadFile(filepath.Join(dir, manifest.ComposeFile))
			must(err)
			// Keep production config, storage and entrypoints. Isolate the network,
			// use loopback ports, and replace the public wiki image with this checkout.
			manifest.ID = id
			manifest.ComposeFile = "compose.yaml"
			manifest.Routes = nil
			manifest.PathRoutes = nil
			service, port := "webdav", "6065"
			if kind == "wiki" {
				service, port = "wiki", "8080"
			}
			var compose map[string]any
			must(yaml.Unmarshal(raw, &compose))
			compose["networks"].(map[string]any)["edge"] = map[string]any{"external": true, "name": network}
			app := compose["services"].(map[string]any)[service].(map[string]any)
			if kind == "fileshare-webdav" {
				delete(compose["networks"].(map[string]any), "default")
				app["networks"] = []string{"edge"}
				compose["services"].(map[string]any)["webdav-config"].(map[string]any)["network_mode"] = "none"
			}
			app["ports"] = []string{"127.0.0.1::" + port}
			if kind == "wiki" {
				delete(app, "build")
				app["image"] = network + ":fixture"
			}
			bundle := func(version string) []byte {
				manifest.Version = version
				app["labels"] = map[string]string{"fixture.version": version}
				if version == "3" {
					app["healthcheck"] = map[string]any{"test": []string{"CMD", "/missing-fixture-probe"}, "interval": "1s", "retries": 1}
				}
				body, err := yaml.Marshal(manifest)
				must(err)
				spec, err := yaml.Marshal(compose)
				must(err)
				return fixtureComposeBundle(t, string(body), string(spec))
			}
			must(m.applyBundle(ctx, id, "1", bundle("1")))
			t.Cleanup(func() {
				c, cancel := context.WithTimeout(context.Background(), 40*time.Second)
				defer cancel()
				cmd := exec.CommandContext(c, "docker", "compose", "-p", m.projectName(id), "down", "-v", "--remove-orphans")
				cmd.Dir = m.projectDir(id)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Errorf("cleanup: %v %s", err, out)
				}
			})
			must(m.Install(ctx, id, map[string]string{"admin_username": "alice", "admin_password": "fixture-file-password"}))
			for deadline := time.Now().Add(time.Minute); ; {
				s, _, err := m.GetInstalled(ctx, id)
				must(err)
				if s.Status == "running" {
					break
				}
				if s.ErrorMessage != nil {
					t.Fatal(*s.ErrorMessage)
				}
				if time.Now().After(deadline) {
					t.Fatal("install timeout")
				}
				time.Sleep(200 * time.Millisecond)
			}
			request := func(method, path, body string) string {
				t.Helper()
				addr, err := exec.CommandContext(ctx, "docker", "port", m.ContainerName(id, service), port+"/tcp").Output()
				must(err)
				req, err := http.NewRequestWithContext(ctx, method, "http://"+strings.TrimSpace(string(addr))+path, strings.NewReader(body))
				must(err)
				if kind == "wiki" {
					req.Header.Set("Content-Type", "application/json")
					req.AddCookie(&http.Cookie{Name: "itp_employee_session", Value: "fixture"})
				} else {
					req.SetBasicAuth("alice", "fixture-file-password")
				}
				resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
				must(err)
				defer resp.Body.Close()
				data, err := io.ReadAll(resp.Body)
				must(err)
				if resp.StatusCode/100 != 2 {
					t.Fatalf("%s %s: %s %.150s", method, path, resp.Status, data)
				}
				return string(data)
			}
			write := func(n int) {
				if kind == "wiki" {
					request("POST", "/api/portal/wiki/page", fmt.Sprintf(`{"path":"guide","title":"Guide","content":"revision%d"}`, n))
				} else {
					request("PUT", fmt.Sprintf("/report%d.bin", n), fmt.Sprintf("file%d\x00\xff", n))
				}
			}
			verify := func(n int) {
				t.Helper()
				if kind == "wiki" {
					if !strings.Contains(request("GET", "/api/portal/wiki/page?path=guide", ""), fmt.Sprintf("revision%d", n)) {
						t.Fatal("missing wiki content")
					}
					var count int
					must(pool.QueryRow(ctx, "SELECT count(*) FROM wiki_revisions WHERE author='alice'").Scan(&count))
					if count != n {
						t.Fatalf("unexpected revisions: %d", count)
					}
				} else {
					for i := 1; i <= n; i++ {
						if request("GET", fmt.Sprintf("/report%d.bin", i), "") != fmt.Sprintf("file%d\x00\xff", i) {
							t.Fatal("file mismatch")
						}
					}
				}
			}
			write(1)
			verify(1)
			must(m.applyBundle(ctx, id, "2", bundle("2")))
			verify(1)
			write(2)
			verify(2)
			// The candidate serves traffic but fails its readiness probe. Confirm a
			// write after the snapshot survives the switch back to version 2.
			candidate := bundle("3")
			short, cancel := context.WithTimeout(ctx, 40*time.Second)
			result := make(chan error, 1)
			go func() {
				result <- m.applyBundle(short, id, "3", candidate)
				close(result)
			}()
			defer func() {
				cancel()
				<-result // also wait for cleanup on an early assertion failure
			}()
			container := m.ContainerName(id, service)
			for {
				select {
				case err := <-result:
					t.Fatalf("update finished before unhealthy probe: %v", err)
				case <-short.Done():
					t.Fatal("candidate never reported unhealthy")
				case <-time.After(300 * time.Millisecond):
				}
				out, err := exec.CommandContext(ctx, "docker", "inspect", "-f", `{{index .Config.Labels "fixture.version"}} {{if .State.Health}}{{.State.Health.Status}}{{end}}`, container).Output()
				if err == nil && strings.TrimSpace(string(out)) == "3 unhealthy" {
					break
				}
			}
			write(3)
			verify(3)
			cancel() // end the health wait once the failed check and write are proven
			if err := <-result; err == nil || !strings.Contains(err.Error(), "rolled back to 2") {
				t.Fatalf("expected rollback, got %v", err)
			}
			label, err := exec.CommandContext(ctx, "docker", "inspect", "-f", `{{index .Config.Labels "fixture.version"}}`, container).Output()
			must(err)
			if strings.TrimSpace(string(label)) != "2" {
				t.Fatalf("unexpected version after rollback: %s", label)
			}
			verify(3)
			write(4)
			verify(4)
			if kind == "wiki" {
				dumps, err := filepath.Glob(filepath.Join(m.SnapshotDir, "*.dump"))
				must(err)
				if len(dumps) != 2 {
					t.Fatalf("expected two database snapshots, got %d", len(dumps))
				}
				pg := os.Getenv("STATEFUL_PG")
				must(exec.CommandContext(ctx, "docker", "exec", pg, "createdb", "-U", "postgres", "restored").Run())
				dump, err := os.Open(dumps[1])
				must(err)
				defer dump.Close()
				restore := exec.CommandContext(ctx, "docker", "exec", "-i", pg, "pg_restore", "--exit-on-error", "-U", "postgres", "-d", "restored")
				restore.Stdin = dump
				if out, err := restore.CombinedOutput(); err != nil {
					t.Fatalf("restore: %v %.250s", err, out)
				}
				out, err := exec.CommandContext(ctx, "docker", "exec", pg, "psql", "-U", "postgres", "-d", "restored", "-Atc", "SELECT count(*) FROM wiki_revisions WHERE author='alice'").Output()
				must(err)
				if !bytes.Equal(bytes.TrimSpace(out), []byte("2")) {
					t.Fatalf("restored revisions: %s", out)
				}
			} else {
				archives, err := filepath.Glob(filepath.Join(m.SnapshotDir, "volumes", "*.tar.gz"))
				must(err)
				if len(archives) != 2 {
					t.Fatalf("expected two config snapshots, got %d", len(archives))
				}
				for _, path := range archives {
					f, err := os.Open(path)
					must(err)
					defer f.Close()
					gz, err := gzip.NewReader(f)
					must(err)
					defer gz.Close()
					reader := tar.NewReader(gz)
					found := false
					for {
						h, err := reader.Next()
						if err == io.EOF {
							break
						}
						must(err)
						if filepath.Base(h.Name) == "config.yml" {
							data, err := io.ReadAll(reader)
							must(err)
							found = bytes.Contains(data, []byte("fixture-file-password"))
						}
					}
					if !found {
						t.Fatal("missing WebDAV config in update snapshot")
					}
				}
			}
		})
	}
}
