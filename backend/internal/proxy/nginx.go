// Package proxy manages the edge nginx's per-module vhost files. Routing a
// module means writing a small server block into the shared conf.d
// directory (bind-mounted into both this container and the nginx
// container) and telling nginx to reload; unrouting means deleting those
// files and reloading again. This avoids nginx needing to know about
// modules on its own — the control plane owns the mapping.
package proxy

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
)

type nginxReloader interface {
	ReloadNginx(ctx context.Context, containerName string) error
}

type Manager struct {
	confDir       string
	containerName string
	docker        nginxReloader

	// ca issues the HTTPS certificates; https is the platform-wide switch
	// (Settings): when on, every module vhost and the main site are served
	// over HTTPS and plain HTTP just redirects.
	ca    caHolder
	https atomic.Bool

	providerMu sync.RWMutex
	provider   CertProvider // nil = the local authority
}

func NewManager(dockerClient nginxReloader, confDir, containerName string) *Manager {
	return &Manager{docker: dockerClient, confDir: confDir, containerName: containerName}
}

// SetCAStore says where the certificate authority is kept.
func (m *Manager) SetCAStore(s CAStore) { m.ca.store = s }

// SetHTTPS turns HTTPS mode on or off for vhosts written from now on. Call
// ReapplyRoutes-style code afterwards for the ones already written.
func (m *Manager) SetHTTPS(on bool) { m.https.Store(on) }

// HTTPS reports whether HTTPS mode is on.
func (m *Manager) HTTPS() bool { return m.https.Load() }

// internalGatewayIP is nginx's own fixed address on the edge network (see
// docker-compose.yaml's edge network IPAM config) — the one address the
// internal gateway advertises as a NetBird route, so a private route's
// address needs to be reachable there specifically, not wherever Docker
// happens to assign nginx next time it's recreated.
const internalGatewayIP = "10.201.28.2"

// RouteTarget is one hostname->upstream mapping to write for a module.
// Name is "" for a module's primary route.
//
// PrivatePort is 0 for a normal public route (reachable at Hostname on the
// shared public port). A non-zero value instead makes this route private:
// reachable only at internalGatewayIP:PrivatePort, which the public
// internet was never given a path to and only VPN-connected devices can
// reach (via the internal gateway's advertised route) — see
// modules/README or the Settings/module-visibility docs for the full
// picture. Because there's no DNS for VPN clients to tell modules apart
// by hostname the way the public path does, a private route gets its own
// dedicated port instead of sharing one via Host-header routing.
type RouteTarget struct {
	Name        string
	Hostname    string
	Upstream    string
	PrivatePort int
	// TLS means this route needs a real HTTPS/WSS listener (self-signed
	// cert) rather than the usual plain-HTTP vhost — see
	// modules.Manifest.NeedsTLS for why a module would set this.
	TLS bool
	// Access is the module whose group rule is checked before a request is
	// passed on (see package access), or "" for no check. Devices sign in to
	// these addresses themselves, so the check reads the user name they send.
	Access string
}

// Stage outside the *.conf include pattern. An interrupted write or full
// disk must leave the last complete snippet available for the next boot.
func writeConfig(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".nginx-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Chmod(0644)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (m *Manager) confPath(moduleID, routeName string) string {
	if routeName == "" {
		routeName = "default"
	}
	return filepath.Join(m.confDir, moduleID+"__"+routeName+".conf")
}

// pathsDir holds location-only snippets included from inside the main
// site's own server block (see nginx/templates/default.conf.template's
// `include .../paths/*.conf`) — a `location` block isn't valid outside a
// `server` block, so these can't just be dropped in confDir itself
// alongside the other modules' whole standalone server blocks.
func (m *Manager) pathsDir() string {
	return filepath.Join(m.confDir, "paths")
}

func (m *Manager) pathRouteConfPath(moduleID string) string {
	return filepath.Join(m.pathsDir(), moduleID+".conf")
}

// SetRoutes replaces the complete set of vhosts for one module,
// then reloads nginx once.
//
// A module route always gets a plain HTTP/1.1 vhost here — that's not a
// fit for every protocol (NetBird's netbird-server route is deliberately
// left out of routes entirely because its client protocol is native gRPC,
// and plaintext HTTP/2 protocol detection in nginx is a per-listen-socket
// setting, not per-vhost, so it can't share this shared port-80 socket
// with every other module's plain vhost; it gets a direct host port
// instead — see modules/vpn-netbird/docker-compose.yaml).
//
// WebSocket upgrade support (same $connection_upgrade map used by
// SetPathRoutes, defined once at the http{} level — see
// nginx/templates/upgrade-map.conf.template) is included unconditionally
// here too: harmless for a plain-REST module, load-bearing for video-jitsi,
// whose web frontend signals over a WebSocket to its XMPP server.
// internalOnlyACL admits the office network, the VPN range and this machine
// itself, and refuses every other (i.e. internet) address.
const internalOnlyACL = `    allow 10.0.0.0/8;
    allow 172.16.0.0/12;
    allow 192.168.0.0/16;
    allow 100.64.0.0/10;
    allow 127.0.0.0/8;
    allow fc00::/7;
    allow ::1;
    deny all;

`

func (m *Manager) SetRoutes(ctx context.Context, moduleID string, routes []RouteTarget) error {
	keep := make(map[string]bool, len(routes))
	for _, r := range routes {
		var conf string
		if r.PrivatePort != 0 {
			// Bound to nginx's own fixed edge-network IP, not 0.0.0.0 — this
			// listen address is never published to the host, so it's simply
			// absent from the public internet, not just access-controlled.
			// No server_name/Host-header matching: the port itself is what
			// picks the module, since a VPN client has no DNS to resolve a
			// friendly hostname to this address in the first place.
			conf = fmt.Sprintf(`server {
    listen %s:%d;

    resolver 127.0.0.11 valid=10s;

    location / {
        set $upstream "http://%s";
        proxy_pass $upstream;
        proxy_set_header Host $http_host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
        # Module sites carry their own authentication and some are file
        # shares: nginx's default 1 MB request limit would reject any real
        # file, and buffering a whole upload to disk first stalls big ones.
        client_max_body_size 0;
        proxy_request_buffering off;
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;
    }
}
`, internalGatewayIP, r.PrivatePort, r.Upstream)
		}
		normal := ""
		if r.TLS || m.HTTPS() {
			if _, _, err := m.ensureCert(ctx, moduleID, r.Name, r.Hostname); err != nil {
				return fmt.Errorf("ensure tls cert for %s/%s: %w", moduleID, r.Name, err)
			}
			// Deliberately not the paths ensureSelfSignedCert just returned
			// — those are m.confDir-relative, correct for *this* container's
			// own bind mount (NGINX_CONF_DIR) but not for the nginx
			// container's, which mounts the same host directory at the
			// fixed /etc/nginx/conf.d instead (see docker-compose.yaml).
			// This is the path the directive below actually needs to
			// resolve inside the container that reads it.
			certName := r.Name
			if certName == "" {
				certName = "default"
			}
			certPath := fmt.Sprintf("/etc/nginx/conf.d/tls/%s/%s.crt", moduleID, certName)
			keyPath := fmt.Sprintf("/etc/nginx/conf.d/tls/%s/%s.key", moduleID, certName)
			// Plain :80 redirects rather than proxying — a module that
			// needs TLS (see RouteTarget.TLS), or any module once HTTPS mode is on, needs it for everything, not
			// just the connections that happen to ask for it, since e.g.
			// video-jitsi's own JS assumes every request already got the
			// same origin's real scheme.
			normal = fmt.Sprintf(`server {
    listen 80;
    server_name %[1]s;
`+acmeLocation+`
    location / {
        return 301 https://$host$request_uri;
    }
}

server {
    listen 443 ssl;
    http2 on;
    server_name %[1]s;
    ssl_certificate %[3]s;
    ssl_certificate_key %[4]s;

    resolver 127.0.0.11 valid=10s;

    location / {
        set $upstream "http://%[2]s";
        proxy_pass $upstream;
        proxy_set_header Host $http_host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto https;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
        # Module sites carry their own authentication and some are file
        # shares: nginx's default 1 MB request limit would reject any real
        # file, and buffering a whole upload to disk first stalls big ones.
        client_max_body_size 0;
        proxy_request_buffering off;
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;
    }
}
`, r.Hostname, r.Upstream, certPath, keyPath)
		} else {
			// The upstream is resolved lazily via a variable + Docker's embedded
			// DNS (127.0.0.11), not baked into a literal proxy_pass hostname. A
			// literal hostname is resolved once at config load, and nginx refuses
			// to start at all if it doesn't resolve — so a single stale vhost
			// (module container removed outside the API) would take down routing
			// for every module, including the platform UI. The lazy form just
			// 502s that one route instead.
			normal = fmt.Sprintf(`server {
    listen 80;
    server_name %s;
`+acmeLocation+`
    resolver 127.0.0.11 valid=10s;

    location / {
        set $upstream "http://%s";
        proxy_pass $upstream;
        # $http_host (not $host) — WebDAV MOVE/COPY carry an absolute
        # Destination header built by the client from the URL it connected
        # to, port included. Go's webdav library 502s if the forwarded
        # Host header doesn't match that exactly, and $host silently
        # strips the port, breaking rename/move for every WebDAV module.
        proxy_set_header Host $http_host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
        # Module sites carry their own authentication and some are file
        # shares: nginx's default 1 MB request limit would reject any real
        # file, and buffering a whole upload to disk first stalls big ones.
        client_max_body_size 0;
        proxy_request_buffering off;
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;
    }
}
`, r.Hostname, r.Upstream)
		}
		if r.PrivatePort != 0 {
			// Private means "not on the internet", not "VPN only": the same
			// hostname also answers on the office network, but only to
			// private/VPN addresses. (The VPN path above is kept for people
			// who reach the server through the VPN gateway by port.)
			normal = strings.Replace(normal, "    resolver 127.0.0.11 valid=10s;", internalOnlyACL+"    resolver 127.0.0.11 valid=10s;", 1)
		}
		conf += normal
		if r.Access != "" {
			// Every block that passes requests on to the module asks first.
			location, directive := accessCheck("/_access/"+r.Access, r.Access, "basic")
			const proxying = "    location / {\n        set $upstream"
			conf = strings.ReplaceAll(conf, proxying, location+"    location / {\n"+directive+"        set $upstream")
		}

		keep[m.confPath(moduleID, r.Name)] = true
		if err := writeConfig(m.confPath(moduleID, r.Name), []byte(conf)); err != nil {
			return fmt.Errorf("write nginx vhost for %s/%s: %w", moduleID, r.Name, err)
		}
	}
	// An update can drop a hostname. A rollback can also drop a new
	// candidate's hostname. Neither should route to the surviving service.
	removed, err := m.pruneVhosts(moduleID, keep)
	if err != nil || (!removed && len(routes) == 0) {
		return err
	}
	if err := m.docker.ReloadNginx(ctx, m.containerName); err != nil {
		return fmt.Errorf("reload nginx: %w", err)
	}
	return nil
}

// RemoveRoutes deletes all of a module's vhosts, if any, and reloads
// nginx. Safe to call for modules that were never routed.
func (m *Manager) RemoveRoutes(ctx context.Context, moduleID string) error {
	// Unconditional and separate from the vhost-file check below — a
	// module can have had NeedsTLS at some point without necessarily
	// having a vhost file right now (e.g. disabled), and removing an
	// already-absent directory is a harmless no-op either way.
	if err := os.RemoveAll(m.tlsDir(moduleID)); err != nil {
		return fmt.Errorf("remove tls cert dir for %s: %w", moduleID, err)
	}

	return m.SetRoutes(ctx, moduleID, nil)
}

func (m *Manager) pruneVhosts(moduleID string, keep map[string]bool) (bool, error) {
	entries, err := os.ReadDir(m.confDir)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("list nginx vhosts for %s: %w", moduleID, err)
	}
	removed := false
	for _, entry := range entries {
		owner, _, ok := strings.Cut(entry.Name(), "__")
		if !ok || owner != moduleID || entry.IsDir() || !strings.HasSuffix(entry.Name(), ".conf") {
			continue
		}
		path := filepath.Join(m.confDir, entry.Name())
		if keep[path] {
			continue
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return false, fmt.Errorf("remove nginx vhost %s: %w", path, err)
		}
		removed = true
	}
	return removed, nil
}

// HasRoutes reports whether a module has any address written for it.
func (m *Manager) HasRoutes(moduleID string) bool {
	if _, err := os.Stat(m.pathRouteConfPath(moduleID)); err == nil {
		return true
	}
	hosts, err := filepath.Glob(m.confPath(moduleID, "*"))
	return err == nil && len(hosts) > 0
}

// accessCheck is the pair of nginx settings that ask the platform whether a
// request may be passed on to moduleID: an internal location called name, and
// the auth_request line for the location being guarded. If the platform can't
// answer, nginx refuses the request.
func accessCheck(name, moduleID, by string) (location, directive string) {
	location = fmt.Sprintf(`    location = %s {
        internal;
        resolver 127.0.0.11 valid=10s;
        set $access "http://backend:8080";
        proxy_pass $access/api/internal/access?module=%s&by=%s;
        proxy_pass_request_body off;
        proxy_set_header Content-Length "";
        # The check itself must never refuse a large upload.
        client_max_body_size 0;
    }
`, name, moduleID, by)
	return location, fmt.Sprintf("        auth_request %s;\n", name)
}

// PathRouteTarget is one URL-path-prefix -> upstream mapping for a
// feature-module served under the main site's own domain (see PathRoute
// in modules/manifest.go).
type PathRouteTarget struct {
	Path     string
	Upstream string
	// StripPrefix is for a service that expects to live at "/" (ONLYOFFICE):
	// the prefix is removed from the request and announced to the service in
	// X-Forwarded-Host, so the links it builds keep it.
	StripPrefix bool
	// Access is as on RouteTarget; here the check reads the portal session.
	Access string
}

// SetPathRoutes writes (or overwrites) one module's path-based proxy
// snippet — a location block per path prefix, included from inside the
// main site's server block — then reloads nginx.
func (m *Manager) SetPathRoutes(ctx context.Context, moduleID string, targets []PathRouteTarget) error {
	if len(targets) == 0 {
		return m.RemovePathRoutes(ctx, moduleID)
	}
	if err := os.MkdirAll(m.pathsDir(), 0o755); err != nil {
		return fmt.Errorf("create nginx paths dir: %w", err)
	}
	var conf string
	for _, t := range targets {
		extra := ""
		if t.StripPrefix {
			extra = fmt.Sprintf(`        rewrite ^%[1]s/(.*)$ /$1 break;
        proxy_set_header X-Forwarded-Host $http_host%[1]s;
        client_max_body_size 100m;
`, t.Path)
		}
		directive := ""
		if t.Access != "" {
			// Named by path: all modules' paths share one server block.
			var location string
			location, directive = accessCheck("/_access"+t.Path, t.Access, "session")
			conf += location
		}
		conf += fmt.Sprintf(`    location %s/ {
%s        resolver 127.0.0.11 valid=10s;
        set $upstream "http://%s";
        proxy_pass $upstream;
        proxy_set_header Host $http_host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        # WebSocket upgrade support (see modules/chat and
        # nginx/templates/upgrade-map.conf.template for $connection_upgrade)
        # — harmless for a plain-REST module like wiki, since nginx only
        # actually upgrades the connection if the client's own request
        # asked for one via the Upgrade header in the first place.
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
        # A WebSocket connection is meant to stay open far longer than a
        # normal request — without this nginx would silently kill an idle
        # chat connection after its default 60s read/send timeout.
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;
%s    }
`, t.Path, directive, t.Upstream, extra)
	}
	if err := writeConfig(m.pathRouteConfPath(moduleID), []byte(conf)); err != nil {
		return fmt.Errorf("write nginx path routes for %s: %w", moduleID, err)
	}
	if err := m.docker.ReloadNginx(ctx, m.containerName); err != nil {
		return fmt.Errorf("reload nginx: %w", err)
	}
	return nil
}

// RemovePathRoutes deletes a module's path-route snippet, if any, and
// reloads nginx. Safe to call for modules that never had one.
func (m *Manager) RemovePathRoutes(ctx context.Context, moduleID string) error {
	f := m.pathRouteConfPath(moduleID)
	if err := os.Remove(f); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("remove nginx path routes %s: %w", f, err)
	}
	if err := m.docker.ReloadNginx(ctx, m.containerName); err != nil {
		return fmt.Errorf("reload nginx: %w", err)
	}
	return nil
}

// acmeWebroot is the directory Let's Encrypt's HTTP challenge tokens are
// written into (seen from this container); nginx serves
// /.well-known/acme-challenge/ from the same directory over plain HTTP.
func (m *Manager) acmeWebroot() string { return filepath.Join(m.confDir, "acme") }

// ACMEWebroot is the webroot for the HTTP challenge.
func (m *Manager) ACMEWebroot() string { return m.acmeWebroot() }

// acmeLocation answers Let's Encrypt's HTTP challenge. It must be reachable
// over plain HTTP on every address, so it sits in the main site and in each
// module's port-80 server, ahead of any redirect to HTTPS.
const acmeLocation = `    location ^~ /.well-known/acme-challenge/ {
        root /etc/nginx/conf.d/acme;
        default_type text/plain;
    }
`

// mainSiteDir holds snippets included from inside the main site's server
// block (nginx/templates/default.conf.template includes server/*.conf).
func (m *Manager) mainSiteDir() string { return filepath.Join(m.confDir, "server") }

func (m *Manager) mainSiteTLSPath() string   { return filepath.Join(m.mainSiteDir(), "tls.conf") }
func (m *Manager) mainSiteNamesPath() string { return filepath.Join(m.mainSiteDir(), "names.conf") }

// ApplyMainSite makes the platform's own address (domain) follow the saved
// settings, then reloads nginx:
//
//   - it answers to domain (added to the name the template was rendered with,
//     so a domain changed in Settings takes effect without recreating nginx);
//   - in HTTPS mode it also listens on 443 with a certificate and sends plain
//     HTTP to HTTPS; otherwise the HTTPS snippet and certificate are removed.
func (m *Manager) ApplyMainSite(ctx context.Context, domain string) error {
	if err := m.ensureMainSiteTemplate(ctx); err != nil {
		return err
	}
	if err := os.MkdirAll(m.mainSiteDir(), 0o755); err != nil {
		return fmt.Errorf("create nginx server dir: %w", err)
	}
	if err := writeConfig(m.mainSiteNamesPath(), []byte("    server_name "+domain+";\n"+acmeLocation)); err != nil {
		return fmt.Errorf("write main site names: %w", err)
	}
	path := m.mainSiteTLSPath()
	if !m.HTTPS() {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove main site tls config: %w", err)
		}
		if err := os.RemoveAll(m.tlsDir("_main")); err != nil {
			return fmt.Errorf("remove main site certificate: %w", err)
		}
	} else {
		if _, _, err := m.ensureCert(ctx, "_main", "", domain); err != nil {
			return fmt.Errorf("main site certificate: %w", err)
		}
		conf := `    listen 443 ssl;
    http2 on;
    ssl_certificate /etc/nginx/conf.d/tls/_main/default.crt;
    ssl_certificate_key /etc/nginx/conf.d/tls/_main/default.key;
    # Plain HTTP only ever redirects to HTTPS — except the CA certificate,
    # which a device that doesn't trust the platform yet has to be able to
    # fetch over plain HTTP.
    set $force_https $scheme;
    if ($request_uri = /api/ca.crt) {
        set $force_https keep;
    }
    if ($request_uri ~ ^/\.well-known/acme-challenge/) {
        set $force_https keep;
    }
    if ($force_https = http) {
        return 301 https://$host$request_uri;
    }
`
		if err := writeConfig(path, []byte(conf)); err != nil {
			return fmt.Errorf("write main site tls config: %w", err)
		}
	}
	if err := m.docker.ReloadNginx(ctx, m.containerName); err != nil {
		return fmt.Errorf("reload nginx: %w", err)
	}
	return nil
}

// ensureMainSiteTemplate restarts nginx once if the main site's generated
// config predates the "include server/*.conf" line (an install upgraded from
// before HTTPS support): nginx renders that file from its template only when
// the container starts, so without this the 443 snippet would never load.
func (m *Manager) ensureMainSiteTemplate(ctx context.Context) error {
	b, err := os.ReadFile(filepath.Join(m.confDir, "default.conf"))
	if err != nil || strings.Contains(string(b), "conf.d/server/*.conf") {
		return nil // not there yet, or already current
	}
	r, ok := m.docker.(interface {
		RestartContainer(ctx context.Context, containerName string) error
	})
	if !ok {
		return nil
	}
	if err := r.RestartContainer(ctx, m.containerName); err != nil {
		return fmt.Errorf("restart nginx to load its new template: %w", err)
	}
	return nil
}
