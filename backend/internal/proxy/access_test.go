package proxy

import (
	"os"
	"strings"
	"testing"
)

func TestCheckedRoutesGetAuthRequest(t *testing.T) {
	ctx := t.Context()
	m := NewManager(noReload{}, t.TempDir(), "fixture")
	m.SetCAStore(&memStore{})
	read := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	// Private route, plain and HTTPS: every server block that passes requests on
	// is checked.
	for _, tls := range []bool{false, true} {
		r := RouteTarget{Hostname: "files.example.test", Upstream: "files:80", PrivatePort: 9100, TLS: tls, Access: "fileshare-webdav"}
		if err := m.SetRoutes(ctx, "fileshare-webdav", []RouteTarget{r}); err != nil {
			t.Fatal(err)
		}
		conf := read(m.confPath("fileshare-webdav", ""))
		proxied := strings.Count(conf, "proxy_pass $upstream;")
		if proxied != 2 || strings.Count(conf, "auth_request /_access/fileshare-webdav;") != proxied ||
			strings.Count(conf, "location = /_access/fileshare-webdav {") != proxied ||
			!strings.Contains(conf, "module=fileshare-webdav&by=basic") {
			t.Fatalf("tls=%t:\n%s", tls, conf)
		}
	}
	if err := m.SetRoutes(ctx, "video-jitsi", []RouteTarget{{Hostname: "video.example.test", Upstream: "v:80"}}); err != nil {
		t.Fatal(err)
	}
	if conf := read(m.confPath("video-jitsi", "")); strings.Contains(conf, "auth_request") || strings.Contains(conf, "_access") {
		t.Fatal(conf)
	}
	err := m.SetPathRoutes(ctx, "chat", []PathRouteTarget{
		{Path: "/api/portal/chat", Upstream: "chat:80", Access: "chat"},
		{Path: "/api/chat", Upstream: "chat:80"},
	})
	if err != nil {
		t.Fatal(err)
	}
	conf := read(m.pathRouteConfPath("chat"))
	if strings.Count(conf, "auth_request ") != 1 || !strings.Contains(conf, "location = /_access/api/portal/chat {") ||
		!strings.Contains(conf, "module=chat&by=session") {
		t.Fatal(conf)
	}
}
