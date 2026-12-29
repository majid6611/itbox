package proxy

import (
	"context"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The stand-ins: "backend" answers the access check (403 for dana), "upstream"
// is the module, saying what reached it.
const accessBackendStub = `
import base64, http.server
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(s):
        who = s.headers.get("Cookie", "")
        a = s.headers.get("Authorization", "")
        if a.startswith("Basic "):
            who = base64.b64decode(a[6:]).decode()
        s.send_response(403 if "dana" in who else 204)
        s.end_headers()
http.server.ThreadingHTTPServer(("", 8080), H).serve_forever()
`

const accessUpstreamStub = `
import http.server
class H(http.server.BaseHTTPRequestHandler):
    def reply(s):
        n = int(s.headers.get("Content-Length") or 0)
        got = len(s.rfile.read(n))
        body = f"reached {s.command} {got} {s.headers.get('Destination', '')}".encode()
        s.send_response(200)
        s.send_header("Content-Length", str(len(body)))
        s.end_headers()
        s.wfile.write(body)
    do_GET = do_PUT = do_MOVE = do_OPTIONS = do_PROPFIND = reply
http.server.ThreadingHTTPServer(("", 80), H).serve_forever()
`

const accessClient = `
import base64, http.client, sys
host, method, path, user, size = sys.argv[1:6]
h = {"Host": host}
if user.startswith("cookie:"):
    h["Cookie"] = user[7:]
elif user:
    h["Authorization"] = "Basic " + base64.b64encode((user + ":x").encode()).decode()
if method == "MOVE":
    h["Destination"] = "http://" + host + "/new"
c = http.client.HTTPConnection("front", 80, timeout=30)
c.request(method, path, body=b"x" * int(size) or None, headers=h)
r = c.getresponse()
print(r.status, r.read().decode(errors="replace")[:200])
`

func TestDockerAccessThroughNginx(t *testing.T) {
	if os.Getenv("TEST_DOCKER") == "" {
		t.Skip("TEST_DOCKER not set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	name := "access-" + strings.ToLower(rand.Text())[:12]
	docker := func(args ...string) string {
		t.Helper()
		out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("docker %v: %v: %s", args[:2], err, out)
		}
		return string(out)
	}
	cleanup := func(args ...string) {
		t.Cleanup(func() {
			c, stop := context.WithTimeout(context.Background(), 30*time.Second)
			defer stop()
			if out, err := exec.CommandContext(c, "docker", args...).CombinedOutput(); err != nil {
				t.Errorf("cleanup: %v: %s", err, out)
			}
		})
	}
	docker("network", "create", "--internal", name)
	cleanup("network", "rm", name)
	for alias, script := range map[string]string{"backend": accessBackendStub, "upstream": accessUpstreamStub} {
		docker("run", "-d", "--name", name+"-"+alias, "--network", name, "--network-alias", alias, "python:3.12-alpine", "python", "-u", "-c", script)
		cleanup("rm", "-fv", name+"-"+alias)
	}

	conf := t.TempDir()
	m := NewManager(noReload{}, conf, "fixture")
	if err := m.SetRoutes(ctx, "fileshare-webdav", []RouteTarget{{Hostname: "files.test", Upstream: "upstream:80", Access: "fileshare-webdav"}}); err != nil {
		t.Fatal(err)
	}
	if err := m.SetPathRoutes(ctx, "chat", []PathRouteTarget{{Path: "/api/portal/chat", Upstream: "upstream:80", Access: "chat"}}); err != nil {
		t.Fatal(err)
	}
	main := "map $http_upgrade $connection_upgrade { default upgrade; '' close; }\n" +
		"server {\n  listen 80 default_server;\n  client_max_body_size 30m;\n  include /etc/nginx/conf.d/paths/*.conf;\n  location / { return 404; }\n}\n"
	if err := os.WriteFile(filepath.Join(conf, "default.conf"), []byte(main), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(conf, 0o755); err != nil {
		t.Fatal(err)
	}
	front := name + "-front"
	docker("create", "--name", front, "--network", name, "--network-alias", "front", "nginx:1.27-alpine")
	cleanup("rm", "-fv", front)
	docker("cp", conf+"/.", front+":/etc/nginx/conf.d")
	docker("start", front)

	ask := func(host, method, path, user, size string) string {
		t.Helper()
		var out []byte
		var err error
		for range 20 {
			out, err = exec.CommandContext(ctx, "docker", "exec", name+"-upstream", "python", "-c", accessClient, host, method, path, user, size).CombinedOutput()
			if err == nil {
				return strings.TrimSpace(string(out))
			}
			time.Sleep(500 * time.Millisecond)
		}
		t.Fatalf("request: %v: %s (nginx: %s)", err, out, docker("logs", front))
		return ""
	}
	want := func(prefix, host, method, path, user, size string) string {
		t.Helper()
		got := ask(host, method, path, user, size)
		if !strings.HasPrefix(got, prefix) {
			t.Fatalf("%s %s%s as %q: %q, want %q", method, host, path, user, got, prefix)
		}
		return got
	}
	// nginx answers 500 until the stand-in backend is listening.
	for range 40 {
		if !strings.HasPrefix(ask("files.test", "GET", "/", "dana", "0"), "500") {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	want("403", "files.test", "GET", "/", "dana", "0")
	want("403", "files.test", "PROPFIND", "/", "dana", "0")
	want("403", "files.test", "PUT", "/big", "dana", "5000000")
	want("200 reached GET", "files.test", "GET", "/", "sam", "0")
	want("200 reached GET", "files.test", "GET", "/", "", "0")
	want("200 reached OPTIONS", "files.test", "OPTIONS", "/", "", "0")
	want("200 reached PUT 5000000", "files.test", "PUT", "/big", "sam", "5000000")
	want("200 reached PROPFIND", "files.test", "PROPFIND", "/", "sam", "0")
	want("200 reached MOVE 0 http://files.test/new", "files.test", "MOVE", "/old", "sam", "0")
	want("404", "files.test", "GET", "/_access/fileshare-webdav", "sam", "0")
	want("403", "main.test", "GET", "/api/portal/chat/ws", "cookie:itp_employee_session=dana", "0")
	want("200 reached GET", "main.test", "GET", "/api/portal/chat/ws", "cookie:itp_employee_session=sam", "0")
	want("404", "main.test", "GET", "/_access/api/portal/chat", "", "0")

	// With the platform down nothing is passed on.
	docker("rm", "-f", name+"-backend")
	docker("run", "-d", "--name", name+"-backend", "python:3.12-alpine", "true") // keeps the cleanup valid
	got := ask("files.test", "GET", "/", "sam", "0")
	if strings.Contains(got, "reached") || !strings.HasPrefix(got, "500") {
		t.Fatalf("platform down: %q", got)
	}
}
