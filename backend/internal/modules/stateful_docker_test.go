package modules

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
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
	"it-platform/backend/internal/moduledb"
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
	url := "postgres://postgres:" + network + "@" + cmp.Or(os.Getenv("STATEFUL_DB_HOST"), "db") + ":5432/postgres?sslmode=disable"
	pool, err := db.Connect(ctx, strings.Replace(url, "db:5432", os.Getenv("STATEFUL_ADDR"), 1))
	must(err)
	defer pool.Close()
	must(db.Migrate(ctx, pool, "", t.TempDir()))
	_, err = pool.Exec(ctx, "INSERT INTO employee_sessions(token,username,expires_at) VALUES ('fixture','alice',now()+interval '1 hour')")
	must(err)
	for _, kind := range []string{"chat", "fileshare-webdav", "wiki"} {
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
			first, stable, next := "1", "2", "3"
			if kind == "chat" {
				first, stable, next = "1.0.5", "1.0.6", manifest.Version
			}
			if kind != "fileshare-webdav" {
				service, port = kind, "8080"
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
			delete(app, "build")
			if kind == "wiki" {
				app["image"] = network + ":fixture"
			}
			database := manifest.Database
			migrations := map[string]string{}
			if database != nil {
				files, err := filepath.Glob(filepath.Join(dir, "service/internal/dbx/migrations/*.sql"))
				must(err)
				for _, f := range files {
					body, err := os.ReadFile(f)
					must(err)
					migrations["service/internal/dbx/migrations/"+filepath.Base(f)] = string(body)
				}
			}
			bundle := func(version string) []byte {
				manifest.Version = version
				// The old Chat builds predate the module's own database login;
				// updating to this checkout moves it onto one, and rolling
				// back moves it off again.
				manifest.Database = database
				if kind == "chat" && version != next {
					manifest.Database = nil
				}
				app["labels"] = map[string]string{"fixture.version": version}
				if kind == "chat" {
					app["image"] = network + ":chat-" + version
				}
				if kind == "fileshare-webdav" {
					// Start on the original 1.0.4 server, using the same volumes.
					app["image"] = network + ":webdav"
					if version == first {
						app["image"] = "ghcr.io/hacdias/webdav@sha256:ec929cdb51f884a0ea826679258bbf8edd28b66c9dc93614a5a60fa71e0ada19"
					}
				}
				if version == next {
					app["healthcheck"] = map[string]any{"test": []string{"CMD", "/missing-fixture-probe"}, "interval": "1s", "retries": 1}
				}
				body, err := yaml.Marshal(manifest)
				must(err)
				spec, err := yaml.Marshal(compose)
				must(err)
				return fixtureComposeBundle(t, string(body), string(spec), migrations)
			}
			must(m.applyBundle(ctx, id, first, bundle(first)))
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
			// Docker publishes the port before the service listens on it, so a
			// first request can be reset. Wait until the address answers at all
			// (any HTTP status) before the first real request to it, so a write
			// is never sent twice.
			answered := map[string]bool{}
			waitAnswers := func(addr string) {
				t.Helper()
				if answered[addr] {
					return
				}
				for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(200 * time.Millisecond) {
					resp, err := (&http.Client{Timeout: 2 * time.Second}).Get("http://" + addr + "/")
					if err == nil {
						resp.Body.Close()
						answered[addr] = true
						return
					}
					if time.Now().After(deadline) {
						t.Fatalf("%s never answered: %v", addr, err)
					}
				}
			}
			request := func(method, path, body string) string {
				t.Helper()
				addr, err := exec.CommandContext(ctx, "docker", "port", m.ContainerName(id, service), port+"/tcp").Output()
				must(err)
				waitAnswers(strings.TrimSpace(string(addr)))
				req, err := http.NewRequestWithContext(ctx, method, "http://"+strings.TrimSpace(string(addr))+path, strings.NewReader(body))
				must(err)
				if kind != "fileshare-webdav" {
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
			const messages = "/api/portal/chat/messages"
			if kind == "chat" {
				// "running" only means the container is up: the chat service
				// creates its tables a moment later, so wait for them.
				for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(300 * time.Millisecond) {
					_, err = pool.Exec(ctx, "INSERT INTO chat_custom_groups(name,created_by) VALUES ('team','alice'); INSERT INTO chat_group_members(group_id,username) VALUES (1,'alice')")
					if err == nil || !strings.Contains(err.Error(), "does not exist") || time.Now().After(deadline) {
						break
					}
				}
				must(err)
			}
			write := func(n int) {
				if kind == "chat" {
					reply := ""
					if n == 3 {
						reply = `,"reply_to_id":1`
					}
					request("POST", messages, fmt.Sprintf(`{"custom_group_id":1,"content":"message%d"%s}`, n, reply))
					return
				}
				if kind == "wiki" {
					request("POST", "/api/portal/wiki/page", fmt.Sprintf(`{"path":"guide","title":"Guide","content":"revision%d"}`, n))
				} else {
					request("PUT", fmt.Sprintf("/report%d.bin", n), fmt.Sprintf("file%d\x00\xff", n))
				}
			}
			verify := func(n int) {
				if kind == "chat" {
					var history struct{ Messages []struct{ Content string } }
					must(json.Unmarshal([]byte(request("GET", messages+"?custom_group=1", "")), &history))
					if len(history.Messages) != n {
						t.Fatalf("chat history: %+v", history)
					}
					for i, msg := range history.Messages {
						if msg.Content != fmt.Sprintf("message%d", i+1) {
							t.Fatalf("message %d: %s", i+1, msg.Content)
						}
					}
					return
				}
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
			checkSchema := func(version string) {
				if kind != "chat" {
					return
				}
				var readState, replies bool
				must(pool.QueryRow(ctx, "SELECT to_regclass('chat_read_state') IS NOT NULL, to_regclass('chat_messages_fts_idx') IS NOT NULL").Scan(&readState, &replies))
				if readState != (version != first) || replies != (version == next) {
					t.Fatalf("schema %s: reads=%v replies=%v", version, readState, replies)
				}
				t.Logf("verified chat schema %s", version)
			}
			checkSchema(first)
			write(1)
			verify(1)
			must(m.applyBundle(ctx, id, stable, bundle(stable)))
			checkSchema(stable)
			verify(1)
			write(2)
			verify(2)
			// The candidate serves traffic but fails its readiness probe. Confirm a
			// write after the snapshot survives the switch back to version 2.
			candidate := bundle(next)
			budget := 40 * time.Second
			if kind == "chat" {
				budget = updateHealthTimeout + time.Minute
			}
			short, cancel := context.WithTimeout(ctx, budget)
			result := make(chan error, 1)
			go func() {
				result <- m.applyBundle(short, id, next, candidate)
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
				if err == nil && strings.TrimSpace(string(out)) == next+" unhealthy" {
					break
				}
			}
			checkSchema(next)
			write(3)
			verify(3)
			// The version under test is on its own limited login by now.
			ownLogin := func(want bool) {
				t.Helper()
				env, err := exec.CommandContext(ctx, "docker", "inspect", "-f", `{{range .Config.Env}}{{println .}}{{end}}`, container).Output()
				must(err)
				if got := strings.Contains(string(env), "//"+moduledb.Login(id)+":"); got != want {
					t.Fatalf("own database login: %v, want %v", got, want)
				}
			}
			if database != nil {
				ownLogin(true)
			}
			if kind != "chat" {
				cancel()
			} // Chat exercises the full production readiness timeout.
			rollbackStart := time.Now()
			if err := <-result; err == nil || !strings.Contains(err.Error(), "rolled back to "+stable) {
				t.Fatalf("expected rollback, got %v", err)
			}
			label, err := exec.CommandContext(ctx, "docker", "inspect", "-f", `{{index .Config.Labels "fixture.version"}}`, container).Output()
			must(err)
			if strings.TrimSpace(string(label)) != stable {
				t.Fatalf("unexpected version after rollback: %s", label)
			}
			if database != nil {
				ownLogin(kind != "chat") // the old Chat is back on the shared one
			}
			verify(3)
			write(4)
			verify(4)
			t.Logf("rollback through verified reads and writes: %s", time.Since(rollbackStart))
			if kind == "chat" {
				checkSchema(next)
				var reply int
				must(pool.QueryRow(ctx, "SELECT reply_to_id FROM chat_messages WHERE content='message3'").Scan(&reply))
				if reply != 1 {
					t.Fatal("lost reply during rollback")
				}
			}
			if kind != "fileshare-webdav" {
				dumps, err := filepath.Glob(filepath.Join(m.SnapshotDir, "*.dump"))
				must(err)
				if len(dumps) != 2 {
					t.Fatalf("expected two database snapshots, got %d", len(dumps))
				}
				pg := os.Getenv("STATEFUL_PG")
				must(exec.CommandContext(ctx, "docker", "exec", pg, "createdb", "-U", "postgres", "restored"+kind).Run())
				dump, err := os.Open(dumps[1])
				must(err)
				defer dump.Close()
				restore := exec.CommandContext(ctx, "docker", "exec", "-i", pg, "pg_restore", "--exit-on-error", "-U", "postgres", "-d", "restored"+kind)
				restore.Stdin = dump
				if out, err := restore.CombinedOutput(); err != nil {
					t.Fatalf("restore: %v %.250s", err, out)
				}
				query := "SELECT count(*) FROM wiki_revisions WHERE author='alice'"
				if kind == "chat" {
					query = "SELECT count(*) FROM chat_messages WHERE to_regclass('chat_messages_fts_idx') IS NULL"
				}
				out, err := exec.CommandContext(ctx, "docker", "exec", pg, "psql", "-U", "postgres", "-d", "restored"+kind, "-Atc", query).Output()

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
