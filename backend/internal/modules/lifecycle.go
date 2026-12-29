package modules

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"it-platform/backend/internal/access"
	"it-platform/backend/internal/docker"
	"it-platform/backend/internal/moduledb"
	"it-platform/backend/internal/proxy"
	"it-platform/backend/internal/registryclient"
	"it-platform/backend/internal/servers"
	"it-platform/backend/internal/syslog"
)

type Status struct {
	ModuleID     string            `json:"module_id"`
	Status       string            `json:"status"` // not_installed | installing | running | stopped | error
	Config       map[string]string `json:"config"`
	InstalledAt  *string           `json:"installed_at,omitempty"`
	ErrorMessage *string           `json:"error_message,omitempty"`
	Visibility   string            `json:"visibility"` // "public" or "private"
	// PrivatePort is set only when Visibility is "private" and a port has
	// actually been allocated (i.e. the module has been routed at least
	// once since going private) — nil otherwise.
	PrivatePort *int `json:"private_port,omitempty"`
	// Server is the second server it runs on; empty on the main one.
	Server string `json:"server,omitempty"`
	// ServerOffline means that server doesn't answer.
	ServerOffline bool `json:"server_offline,omitempty"`
}

type Manager struct {
	registry *Registry
	docker   *docker.Client
	proxy    *proxy.Manager
	db       *pgxpool.Pool
	dataDir  string

	// databaseURL is handed to any module whose manifest sets
	// needs_database: true — see doInstall. Modules that use this connect
	// straight to the platform's own shared Postgres rather than running
	// their own; a deliberate exception to "modules never touch core
	// data" for feature-modules like wiki that need to know who's logged
	// in and what LDAP group they're in, which core already tracks there.
	databaseURL string

	// SnapshotDir is where pre-update database snapshots go.
	SnapshotDir string

	// Servers knows the second servers; nil means there are none.
	Servers *servers.Service

	// baseDomain is mutable at runtime (see SetBaseDomain) — an admin can
	// change it from the Settings panel without a redeploy, so every
	// access goes through the mutex instead of treating it as read-only
	// after construction.
	baseDomainMu sync.RWMutex
	baseDomain   string

	// theme is mutable at runtime the same way, and for the same reason —
	// an admin picks it from Settings without a redeploy (see SetTheme).
	themeMu sync.RWMutex
	theme   string

	// timeZone is the zone chosen in Settings (see timezone.go).
	timeZone atomic.Pointer[string]

	// certMode says where HTTPS certificates come from (see https.go).
	certMu   sync.RWMutex
	certMode string

	// inFlight guards against two lifecycle operations running
	// concurrently for the same module — e.g. a double-click, or a retry
	// firing before the first attempt's response comes back. Without
	// this, two concurrent Installs can race: one's rendered secrets end
	// up in the database record while a *different* one's secrets are
	// what a service (like Postgres) actually initialized with, leaving
	// the module permanently unable to authenticate to its own database.
	inFlight sync.Map // moduleID string -> struct{}{}

	// registryClient reads the platform's GitHub repo (see backend/internal/
	// registryclient) to discover and download new/updated modules. Nil
	// (Configured() false) is the normal state for a deployment with no
	// registry set up — CheckForUpdates/ApplyUpdate then just no-op.
	registryClient *registryclient.Client

	// updates and updateEntries are CheckForUpdates' cached result:
	// updates is what GET /api/modules reads on every load (cheap,
	// read-only), updateEntries carries the extra fields (checksum, the
	// registry's own module id) ApplyUpdate needs to actually act on one.
	updatesMu     sync.RWMutex
	updates       map[string]UpdateInfo
	updateEntries map[string]registryclient.IndexEntry
}

// NewManager loads the platform's base domain from the database if a
// Settings save has ever persisted one, otherwise seeds that row from
// defaultBaseDomain (the BASE_DOMAIN env var) so existing deployments
// keep working unchanged and there's a row for a future Settings save to
// update.
func NewManager(ctx context.Context, registry *Registry, dockerClient *docker.Client, proxyManager *proxy.Manager, db *pgxpool.Pool, dataDir, defaultBaseDomain, databaseURL string, registryClient *registryclient.Client) (*Manager, error) {
	baseDomain := defaultBaseDomain
	var stored string
	err := db.QueryRow(ctx, `SELECT base_domain FROM platform_settings WHERE id = true`).Scan(&stored)
	switch {
	case err == nil:
		baseDomain = stored
	case errors.Is(err, pgx.ErrNoRows):
		if _, err := db.Exec(ctx, `INSERT INTO platform_settings (id, base_domain) VALUES (true, $1)`, defaultBaseDomain); err != nil {
			return nil, fmt.Errorf("seed platform_settings: %w", err)
		}
	default:
		return nil, fmt.Errorf("load base domain: %w", err)
	}

	theme := "slate"
	if err := db.QueryRow(ctx, `SELECT theme FROM platform_settings WHERE id = true`).Scan(&theme); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("load theme: %w", err)
	}

	mgr := &Manager{registry: registry, docker: dockerClient, proxy: proxyManager, db: db, dataDir: dataDir, baseDomain: baseDomain, theme: theme, databaseURL: databaseURL, registryClient: registryClient}
	if err := mgr.initTimeZone(ctx); err != nil {
		return nil, err
	}
	if err := mgr.initHTTPS(ctx); err != nil {
		return nil, err
	}
	return mgr, nil
}

// beginOp claims exclusive access to a module for the duration of a
// lifecycle operation. Call the returned func to release it — for Install,
// that's at the end of the background goroutine, not when Install itself
// returns. Returns an error if another operation is already in progress.
func (m *Manager) beginOp(moduleID string) (func(), error) {
	if _, loaded := m.inFlight.LoadOrStore(moduleID, struct{}{}); loaded {
		return nil, fmt.Errorf("module %q already has an install/enable/disable/uninstall in progress", moduleID)
	}
	return func() { m.inFlight.Delete(moduleID) }, nil
}

func (m *Manager) projectDir(moduleID string) string {
	return filepath.Join(m.dataDir, moduleID)
}

func (m *Manager) projectName(moduleID string) string {
	return "itp-" + moduleID
}

// BaseDomain returns the domain every module's URL is currently built
// from.
func (m *Manager) BaseDomain() string {
	m.baseDomainMu.RLock()
	defer m.baseDomainMu.RUnlock()
	return m.baseDomain
}

// SetBaseDomain persists a new domain and applies it immediately in
// memory. It only affects modules installed *after* this call — an
// already-running module's domain is baked into its own generated
// config (nginx vhost, and for some modules like NetBird, its own
// config.yaml) at install time, so changing it here doesn't retroactively
// migrate anything already installed.
func (m *Manager) SetBaseDomain(ctx context.Context, domain string) error {
	_, err := m.db.Exec(ctx, `
		INSERT INTO platform_settings (id, base_domain) VALUES (true, $1)
		ON CONFLICT (id) DO UPDATE SET base_domain = $1
	`, domain)
	if err != nil {
		return fmt.Errorf("save base domain: %w", err)
	}
	m.baseDomainMu.Lock()
	m.baseDomain = domain
	m.baseDomainMu.Unlock()
	// The platform's own address follows at once (and its certificate, in
	// HTTPS mode). Modules already installed keep the address they were
	// installed under — see the note above.
	return m.ApplyMainSite(ctx)
}

// Theme returns which of the two shipped color/type directions ("slate"
// or "stone") the frontend should render — see Settings.
func (m *Manager) Theme() string {
	m.themeMu.RLock()
	defer m.themeMu.RUnlock()
	return m.theme
}

// SetTheme persists the platform-wide theme choice and applies it
// immediately in memory. Both portals read this live (via GET /api/theme,
// unauthenticated, since the pre-login screens need it too), so there's
// nothing else to "reinstall" the way SetBaseDomain's callers do — a save
// here takes effect on next page load everywhere.
//
// Plain UPDATE, not SetBaseDomain's INSERT ... ON CONFLICT DO UPDATE — the
// platform_settings row always already exists by the time this can be
// called (NewManager seeds it unconditionally at boot), and Postgres
// checks NOT NULL constraints against an INSERT's candidate row even when
// it's ultimately redirected to the UPDATE branch, so an INSERT that
// omits the (default-less, NOT NULL) base_domain column fails outright.
func (m *Manager) SetTheme(ctx context.Context, theme string) error {
	if theme != "slate" && theme != "stone" {
		return fmt.Errorf("unknown theme %q", theme)
	}
	_, err := m.db.Exec(ctx, `UPDATE platform_settings SET theme = $1 WHERE id = true`, theme)
	if err != nil {
		return fmt.Errorf("save theme: %w", err)
	}
	m.themeMu.Lock()
	m.theme = theme
	m.themeMu.Unlock()
	return nil
}

// Hostname is where a route is published: the bare "<module>.<domain>"
// for the primary (unnamed) route, "<name>.<module>.<domain>" otherwise.
func (m *Manager) Hostname(moduleID, routeName string) string {
	domain := m.BaseDomain()
	if routeName == "" {
		return fmt.Sprintf("%s.%s", moduleID, domain)
	}
	return fmt.Sprintf("%s.%s.%s", routeName, moduleID, domain)
}

// upstream is the container:port a module's route target resolves to,
// following `docker compose`'s deterministic container naming
// (<project>-<service>-<index>). Assumes a single instance of the service.
func (m *Manager) upstream(moduleID string, route Route) string {
	return fmt.Sprintf("%s-%s-1:%d", m.projectName(moduleID), route.Service, route.Port)
}

// ServiceAddr returns the internal container:port address of one of a
// module's own compose services, for backend code (not other modules)
// that needs to talk to it directly — e.g. the identity client calling
// Authentik's API. Not part of the routes/proxy system: this address is
// never exposed to the edge nginx or a browser.
func (m *Manager) ServiceAddr(moduleID, service string, port int) string {
	return m.upstream(moduleID, Route{Service: service, Port: port})
}

// ContainerName returns the deterministic container name for one of a
// module's own compose services (docker compose's <project>-<service>-1
// naming), for backend code that needs to operate on the container
// directly — e.g. restarting it after rewriting its config out-of-band.
func (m *Manager) ContainerName(moduleID, service string) string {
	return fmt.Sprintf("%s-%s-1", m.projectName(moduleID), service)
}

// VolumeName returns the deterministic name of one of a module's own
// named volumes (docker compose's <project>_<volume-key> naming).
func (m *Manager) VolumeName(moduleID, volumeKey string) string {
	return fmt.Sprintf("%s_%s", m.projectName(moduleID), volumeKey)
}

// GetInstalled returns a single module's stored status and config, or
// ok=false if it has no install record at all.
func (m *Manager) GetInstalled(ctx context.Context, moduleID string) (Status, bool, error) {
	var s Status
	var configJSON []byte
	err := m.db.QueryRow(ctx, `
		SELECT im.module_id, im.status, im.config, im.error_message, im.visibility, mpp.port, coalesce(s.name, '')
		FROM installed_modules im
		LEFT JOIN module_private_ports mpp ON mpp.module_id = im.module_id
		LEFT JOIN module_servers ms ON ms.module_id = im.module_id
		LEFT JOIN servers s ON s.id = ms.server_id
		WHERE im.module_id = $1
	`, moduleID,
	).Scan(&s.ModuleID, &s.Status, &configJSON, &s.ErrorMessage, &s.Visibility, &s.PrivatePort, &s.Server)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Status{}, false, nil
		}
		return Status{}, false, fmt.Errorf("query installed_modules: %w", err)
	}
	if err := json.Unmarshal(configJSON, &s.Config); err != nil {
		return Status{}, false, fmt.Errorf("unmarshal config: %w", err)
	}
	return s, true, nil
}

// routeTargets builds the nginx route list for a module. Only the primary
// route (Name == "") is ever private — a named route is always some
// specific secondary thing a module's primary service depends on being
// reachable (not a thing end users browse to directly), so it always
// stays public.
func (m *Manager) routeTargets(ctx context.Context, moduleID string, routes []Route, needsTLS bool) ([]proxy.RouteTarget, error) {
	targets := make([]proxy.RouteTarget, 0, len(routes))
	for _, r := range routes {
		t := proxy.RouteTarget{
			Name:     r.Name,
			Hostname: m.Hostname(moduleID, r.Name),
			Upstream: m.upstream(moduleID, r),
			TLS:      needsTLS,
		}
		// The addresses devices connect to directly: phone calendar and
		// contacts sync, and the network drive.
		if r.Name == "" && deviceModules[moduleID] {
			t.Access = moduleID
		}
		if r.Name == "" {
			visibility, err := m.Visibility(ctx, moduleID)
			if err != nil {
				return nil, err
			}
			if visibility == "private" {
				port, err := m.privatePort(ctx, moduleID)
				if err != nil {
					return nil, err
				}
				t.PrivatePort = port
			}
		}
		targets = append(targets, t)
	}
	return targets, nil
}

var deviceModules = map[string]bool{"fileshare-webdav": true, "calendar-radicale": true, "contacts-radicale": true}

// pathRouteTargets builds the nginx path-route list for a module's
// PathRoutes (see PathRoute in manifest.go) — always reachable under the
// main domain, no public/private visibility concept the way host-routed
// modules have, since these paths are part of the same authenticated app.
func (m *Manager) pathRouteTargets(moduleID string, routes []PathRoute, peer ...string) []proxy.PathRouteTarget {
	targets := make([]proxy.PathRouteTarget, 0, len(routes))
	for _, r := range routes {
		t := proxy.PathRouteTarget{
			Path:        r.Path,
			Upstream:    m.upstream(moduleID, Route{Service: r.Service, Port: r.Port}),
			StripPrefix: r.StripPrefix,
		}
		if len(peer) > 0 {
			t.Upstream = net.JoinHostPort(peer[0], strconv.Itoa(r.Port))
		}
		// Only the employees' paths; a module's admin paths aren't restricted.
		if strings.HasPrefix(r.Path, "/api/portal/") && access.Governed(moduleID) {
			t.Access = moduleID
		}
		targets = append(targets, t)
	}
	return targets
}

func (m *Manager) setPathRoutes(ctx context.Context, moduleID string, routes []PathRoute) error {
	w, remote, err := m.placement(ctx, moduleID)
	if err != nil {
		return err
	}
	if remote {
		return m.proxy.SetPathRoutes(ctx, moduleID, m.pathRouteTargets(moduleID, routes, w.LinkIP()))
	}
	return m.proxy.SetPathRoutes(ctx, moduleID, m.pathRouteTargets(moduleID, routes))
}

// Visibility returns "public" or "private" for a module's primary route —
// "private" (the default — see the 0006 migration) means it's reachable
// only through the internal VPN gateway, not the public internet at all.
func (m *Manager) Visibility(ctx context.Context, moduleID string) (string, error) {
	var v string
	err := m.db.QueryRow(ctx, `SELECT visibility FROM installed_modules WHERE module_id = $1`, moduleID).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return "private", nil
	}
	if err != nil {
		return "", fmt.Errorf("load visibility for %s: %w", moduleID, err)
	}
	return v, nil
}

// SetVisibility persists a module's public/private setting and re-applies
// its nginx route immediately — no reinstall needed, unlike a domain
// change (there's no separately-generated config baked into the module's
// own containers to invalidate here, just which vhost nginx writes).
func (m *Manager) SetVisibility(ctx context.Context, moduleID, visibility string) error {
	if visibility != "public" && visibility != "private" {
		return fmt.Errorf("visibility must be \"public\" or \"private\", got %q", visibility)
	}
	manifest, ok := m.registry.Get(moduleID)
	if !ok {
		return fmt.Errorf("unknown module %q", moduleID)
	}
	if _, err := m.db.Exec(ctx, `UPDATE installed_modules SET visibility = $2, updated_at = now() WHERE module_id = $1`, moduleID, visibility); err != nil {
		return fmt.Errorf("save visibility: %w", err)
	}
	if len(manifest.Routes) == 0 {
		return nil
	}
	targets, err := m.routeTargets(ctx, moduleID, manifest.Routes, manifest.NeedsTLS)
	if err != nil {
		return err
	}
	return m.proxy.SetRoutes(ctx, moduleID, targets)
}

// privatePort returns this module's fixed port on the internal gateway's
// address, allocating one (highest existing + 1, starting at 9100) the
// first time it's needed. Stable for the module's lifetime, not
// re-allocated on every visibility toggle, so "private" -> "public" ->
// "private" again doesn't hand out a different port each time.
func (m *Manager) privatePort(ctx context.Context, moduleID string) (int, error) {
	var port int
	err := m.db.QueryRow(ctx, `SELECT port FROM module_private_ports WHERE module_id = $1`, moduleID).Scan(&port)
	if err == nil {
		return port, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("load private port for %s: %w", moduleID, err)
	}
	err = m.db.QueryRow(ctx, `
		INSERT INTO module_private_ports (module_id, port)
		VALUES ($1, (SELECT COALESCE(MAX(port), 9099) + 1 FROM module_private_ports))
		RETURNING port
	`, moduleID).Scan(&port)
	if err != nil {
		return 0, fmt.Errorf("allocate private port for %s: %w", moduleID, err)
	}
	return port, nil
}

// longOp returns a context detached from the inbound HTTP request, with a
// generous fixed timeout instead. Install/Enable/Disable/Uninstall can
// involve slow work (pulling large images on first install) that must
// survive the request's own connection or proxy timing out — otherwise
// that kills the underlying `docker compose` process mid-pull and leaves
// the module half-installed with no record of what happened.
func longOp() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 10*time.Minute)
}

func randomSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate secret: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// randomSecretBase64 is for the rare config field that specifically
// expects base64 (e.g. NetBird's datastore encryption key) rather than
// the hex "type: secret" fields use everywhere else.
func randomSecretBase64() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate secret: %w", err)
	}
	return base64.StdEncoding.EncodeToString(b), nil
}

// Install validates the submitted config, records the module as
// "installing", and returns immediately — the actual work (which can take
// minutes on a slow connection pulling images for the first time) runs in
// the background. Callers should poll ListStatuses/GetInstalled to see it
// move to "running" or "error". This matters because the previous
// synchronous version tied the whole operation to the inbound HTTP
// request's lifetime: a client or proxy that gave up waiting canceled the
// request context, which killed the underlying `docker compose` process
// mid-pull and left the module stuck half-installed with nothing to show
// for it.
func (m *Manager) Install(ctx context.Context, moduleID string, config map[string]string) error {
	return m.InstallOn(ctx, moduleID, config, 0)
}

// InstallOn is Install with a choice of server; 0 is this one.
func (m *Manager) InstallOn(ctx context.Context, moduleID string, config map[string]string, serverID int) error {
	manifest, ok := m.registry.Get(moduleID)
	if !ok {
		return fmt.Errorf("unknown module %q", moduleID)
	}
	if manifest.ComposeFile == "" {
		return fmt.Errorf("module %q is not yet available to install", moduleID)
	}
	// A config value containing a newline would inject an extra line into
	// the .env file RenderCompose writes (plain KEY=VALUE, one per line),
	// defining a variable nobody asked for. Rejected outright rather than
	// stripped — silently altering what the admin typed could hide a
	// paste error instead of surfacing it.
	for k, v := range config {
		if strings.ContainsAny(v, "\r\n") {
			return fmt.Errorf("config value %q can't contain a newline", k)
		}
	}

	if missing := missingRequirement(manifest.Requires, func(id string) bool {
		_, ok, err := m.GetInstalled(ctx, id)
		return err == nil && ok
	}); missing != "" {
		name := missing
		if other, ok := m.registry.Get(missing); ok {
			name = other.Name
		}
		return fmt.Errorf("Install %s first.", name)
	}

	_, installed, err := m.GetInstalled(ctx, moduleID)
	if err != nil {
		return err
	}
	target, err := m.targetServer(ctx, manifest, installed, serverID)
	if err != nil {
		return err
	}

	// A first install must fit the server. A module that is already
	// installed (an update, a retry) already counts in what is used.
	var already int
	_ = m.db.QueryRow(ctx, `SELECT count(*) FROM installed_modules WHERE module_id = $1 AND status = 'running'`, moduleID).Scan(&already)
	if already == 0 && target == 0 {
		if fit := CheckFit(manifest); fit.Level == FitBlock {
			return errors.New(fit.Message)
		}
	}

	done, err := m.beginOp(moduleID)
	if err != nil {
		return err
	}

	// A module that was installed (or uninstalled) before keeps its data
	// volumes, and those hold the old secrets: reuse them rather than
	// generating new ones that the data no longer matches.
	var previous []byte
	if err := m.db.QueryRow(ctx, `SELECT config FROM installed_modules WHERE module_id = $1`, moduleID).Scan(&previous); err != nil {
		_ = m.db.QueryRow(ctx, `SELECT config FROM module_config_archive WHERE module_id = $1`, moduleID).Scan(&previous)
	}
	if len(previous) > 0 {
		old := map[string]string{}
		if json.Unmarshal(previous, &old) == nil {
			merged := make(map[string]string, len(old)+len(config))
			for k, v := range old {
				merged[k] = v
			}
			for k, v := range config {
				if v != "" {
					merged[k] = v
				}
			}
			config = merged
		}
	}

	_, err = m.db.Exec(ctx, `
		INSERT INTO installed_modules (module_id, status, config, error_message)
		VALUES ($1, 'installing', '{}', NULL)
		ON CONFLICT (module_id) DO UPDATE
		SET status = 'installing', error_message = NULL, updated_at = now()
	`, moduleID)
	if err != nil {
		done()
		return fmt.Errorf("record installing: %w", err)
	}
	// Recorded before the install starts: it decides where everything goes.
	if !installed && m.Servers != nil {
		if err := m.Servers.Place(ctx, moduleID, target); err != nil {
			done()
			return fmt.Errorf("record the module's server: %w", err)
		}
	}

	go func() {
		defer done()
		ctx, cancel := longOp()
		defer cancel()
		if err := m.doInstall(ctx, moduleID, manifest, config, true); err != nil {
			m.markError(moduleID, err)
			return
		}
		syslog.Info(moduleID, "Installed (version %s)", manifest.Version)
		m.refreshHosts(moduleID)
	}()

	return nil
}

func (m *Manager) doInstall(ctx context.Context, moduleID string, manifest *Manifest, config map[string]string, start bool) error {
	resolved := make(map[string]string, len(manifest.ConfigSchema)+3)
	resolved["BASE_DOMAIN"] = m.BaseDomain()
	resolved["MODULE_ID"] = moduleID
	// Modules that ship their own code build it from here; see the wiki
	// module's docker-compose.yaml.
	resolved["MODULE_DIR"] = manifest.Dir
	resolved["MODULE_VERSION"] = manifest.Version
	worker, remote, err := m.placement(ctx, moduleID)
	if err != nil {
		return fmt.Errorf("find the module's server: %w", err)
	}
	engine := m.docker
	if remote {
		engine = m.dockerOn(worker)
	}
	if manifest.NeedsDatabase {
		databaseURL, err := m.databaseFor(ctx, moduleID, manifest)
		if err != nil {
			return fmt.Errorf("set up database access: %w", err)
		}
		if remote {
			if databaseURL, err = remoteDatabaseURL(databaseURL); err != nil {
				return fmt.Errorf("set up database access: %w", err)
			}
		}
		resolved["DATABASE_URL"] = databaseURL
	}
	if manifest.NeedsHostIP {
		ip, err := engine.HostPrimaryIP(ctx)
		if err != nil {
			log.Printf("module %s: %v — installing without it", moduleID, err)
		}
		resolved["HOST_IP"] = advertiseAddresses(ctx, ip, m.BaseDomain())
	}
	for _, field := range manifest.ConfigSchema {
		v, ok := config[field.Key]
		if !ok || v == "" {
			v = field.Default
		}
		if v == "" && field.Type == "secret" {
			generated, err := randomSecret()
			if err != nil {
				return err
			}
			v = generated
		}
		if v == "" && field.Type == "secret_base64" {
			generated, err := randomSecretBase64()
			if err != nil {
				return err
			}
			v = generated
		}
		resolved[field.Key] = v
	}

	for k, v := range addonEnv(manifest.Addons, func(id string) bool { return m.moduleRunning(ctx, id) }) {
		resolved[k] = v
	}

	// Not part of the module's saved settings: it follows the Settings page.
	env := maps.Clone(resolved)
	if tz := m.TimeZone(); tz != "" {
		env[zoneKey] = tz
	}

	dataDir := m.projectDir(moduleID)
	override := ""
	if remote {
		override = publishOnLink(manifest, worker.LinkIP())
	}
	if _, err := docker.RenderCompose(manifest.Dir, manifest.ComposeFile, dataDir, env, override); err != nil {
		return fmt.Errorf("render compose: %w", err)
	}

	// Restore and update must render the files for a later Enable without
	// starting a service the administrator deliberately stopped.
	status := "stopped"
	if start {
		status = "running"
		// An update or reinstall over a running module. Its hook leaves it
		// shutting down, so take it down: "up" alone keeps an unchanged container.
		if m.beforeStop(ctx, moduleID) {
			if err := engine.ComposeDown(ctx, dataDir, m.projectName(moduleID)); err != nil {
				return fmt.Errorf("compose down: %w", err)
			}
		}
		if err := engine.ComposeUp(ctx, dataDir, m.projectName(moduleID)); err != nil {
			return fmt.Errorf("compose up: %w", err)
		}

		if err := m.syncRoutes(ctx, moduleID, manifest); err != nil {
			return err
		}
	}

	configJSON, err := json.Marshal(resolved)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	// Merges (jsonb ||) rather than replaces the stored config. On a
	// fresh install the row starts at '{}', so this is identical to a
	// plain overwrite — but doInstall is also what ApplyUpdate calls to
	// bring an already-running module onto a new version, and some
	// modules stash extra state in this same column after install that
	// never goes through ConfigSchema (compute-mesh's mesh_id, netbird's
	// management_pat). An overwrite here would silently erase that state
	// on every update; a merge preserves it since resolved never
	// contains those keys to begin with.
	_, err = m.db.Exec(ctx, `UPDATE installed_modules SET status = $3, error_message = NULL, config = config || $2::jsonb, updated_at = now() WHERE module_id = $1`,
		moduleID, configJSON, status)
	if err != nil {
		return fmt.Errorf("record install: %w", err)
	}

	return nil
}

func (m *Manager) markError(moduleID string, cause error) {
	syslog.Error(moduleID, "Install or start failed: %v", cause)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := m.db.Exec(ctx, `UPDATE installed_modules SET status = 'error', error_message = $2, updated_at = now() WHERE module_id = $1`,
		moduleID, cause.Error())
	if err != nil {
		log.Printf("mark install error for %s (cause: %v): %v", moduleID, cause, err)
	}
}

func (m *Manager) Disable(_ context.Context, moduleID string) error {
	done, err := m.beginOp(moduleID)
	if err != nil {
		return err
	}
	defer done()

	ctx, cancel := longOp()
	defer cancel()
	if err := m.checkNoAddons(ctx, moduleID); err != nil {
		return err
	}
	if err := m.mustReach(ctx, moduleID); err != nil {
		return err
	}
	m.beforeStop(ctx, moduleID)

	if err := m.proxy.RemoveRoutes(ctx, moduleID); err != nil {
		return fmt.Errorf("unroute module: %w", err)
	}
	if err := m.proxy.RemovePathRoutes(ctx, moduleID); err != nil {
		return fmt.Errorf("unroute module: %w", err)
	}
	dataDir := m.projectDir(moduleID)
	engine, err := m.DockerFor(ctx, moduleID)
	if err != nil {
		return err
	}
	if err := engine.ComposeDown(ctx, dataDir, m.projectName(moduleID)); err != nil {
		return fmt.Errorf("compose down: %w", err)
	}
	if _, err = m.db.Exec(ctx, `UPDATE installed_modules SET status = 'stopped', updated_at = now() WHERE module_id = $1`, moduleID); err != nil {
		return err
	}
	go m.refreshHosts(moduleID)
	return nil
}

func (m *Manager) Enable(_ context.Context, moduleID string) error {
	done, err := m.beginOp(moduleID)
	if err != nil {
		return err
	}
	defer done()
	ctx, cancel := longOp()
	defer cancel()
	if err := m.mustReach(ctx, moduleID); err != nil {
		return err
	}
	if err := m.enableLocked(ctx, moduleID); err != nil {
		return err
	}
	go m.refreshHosts(moduleID)
	return nil
}

// The caller owns the module lifecycle lock.
func (m *Manager) enableLocked(ctx context.Context, moduleID string) error {
	manifest, ok := m.registry.Get(moduleID)
	if !ok {
		return fmt.Errorf("unknown module %q", moduleID)
	}

	// A module with its own database login may need its permissions back (a
	// restored database) or the login switched on again. Others must not
	// depend on this to start.
	if manifest.Database != nil {
		if err := m.SyncDatabaseAccess(ctx); err != nil {
			return err
		}
	}
	dataDir := m.projectDir(moduleID)
	engine, err := m.DockerFor(ctx, moduleID)
	if err != nil {
		return err
	}
	if err := engine.ComposeUp(ctx, dataDir, m.projectName(moduleID)); err != nil {
		return fmt.Errorf("compose up: %w", err)
	}

	if err := m.syncRoutes(ctx, moduleID, manifest); err != nil {
		return err
	}

	_, err = m.db.Exec(ctx, `UPDATE installed_modules SET status = 'running', error_message = NULL, updated_at = now() WHERE module_id = $1`, moduleID)
	return err
}

// Empty route lists matter when the previous version exposed a hostname
// or path that the new manifest no longer declares.
func (m *Manager) syncRoutes(ctx context.Context, moduleID string, manifest *Manifest) error {
	targets, err := m.routeTargets(ctx, moduleID, manifest.Routes, manifest.NeedsTLS)
	if err != nil {
		return fmt.Errorf("route module: %w", err)
	}
	if err := m.proxy.SetRoutes(ctx, moduleID, targets); err != nil {
		return fmt.Errorf("route module: %w", err)
	}
	return m.setPathRoutes(ctx, moduleID, manifest.PathRoutes)
}

// Uninstall stops the stack and forgets the install record. Named volumes
// created by the module's own compose file are left intact; only the
// rendered compose/.env under the module's data dir is removed.
func (m *Manager) Uninstall(_ context.Context, moduleID string) error {
	done, err := m.beginOp(moduleID)
	if err != nil {
		return err
	}
	defer done()

	ctx, cancel := longOp()
	defer cancel()
	if err := m.checkNoAddons(ctx, moduleID); err != nil {
		return err
	}
	m.beforeStop(ctx, moduleID)

	if err := m.proxy.RemoveRoutes(ctx, moduleID); err != nil {
		return fmt.Errorf("unroute module: %w", err)
	}
	if err := m.proxy.RemovePathRoutes(ctx, moduleID); err != nil {
		return fmt.Errorf("unroute module: %w", err)
	}
	dataDir := m.projectDir(moduleID)
	worker, remote, err := m.placement(ctx, moduleID)
	if err != nil {
		return err
	}
	switch {
	case !remote:
		err = m.docker.ComposeDown(ctx, dataDir, m.projectName(moduleID))
	case m.reachable(ctx, worker):
		err = m.dockerOn(worker).ComposeDown(ctx, dataDir, m.projectName(moduleID))
	default:
		// A server that has died must not keep its modules listed for ever.
		syslog.Warn(moduleID, "Uninstalled while %s couldn't be reached. If it comes back, stop its %s containers there.", worker.Name, m.projectName(moduleID))
	}
	if err != nil {
		return fmt.Errorf("compose down: %w", err)
	}
	if err := os.RemoveAll(dataDir); err != nil {
		return fmt.Errorf("remove rendered compose dir: %w", err)
	}
	// Volumes stay, so the secrets they were created with must too.
	if _, err := m.db.Exec(ctx, `
		INSERT INTO module_config_archive (module_id, config)
		SELECT module_id, config FROM installed_modules WHERE module_id = $1
		ON CONFLICT (module_id) DO UPDATE SET config = EXCLUDED.config, archived_at = now()
	`, moduleID); err != nil {
		return fmt.Errorf("keep module config: %w", err)
	}
	if _, err = m.db.Exec(ctx, `DELETE FROM installed_modules WHERE module_id = $1`, moduleID); err != nil {
		return err
	}
	if err := moduledb.Disable(ctx, m.db, moduleID); err != nil {
		return fmt.Errorf("disable database login: %w", err)
	}
	if remote {
		if err := m.Servers.Place(ctx, moduleID, 0); err != nil {
			return fmt.Errorf("forget the module's server: %w", err)
		}
	}
	go m.refreshHosts(moduleID)
	return nil
}

// ListStatuses returns the catalog joined with each module's installed
// status from the database (not_installed if there's no row).
func (m *Manager) ListStatuses(ctx context.Context) ([]Status, error) {
	rows, err := m.db.Query(ctx, `
		SELECT im.module_id, im.status, im.config, im.error_message, im.visibility, mpp.port, coalesce(s.name, '')
		FROM installed_modules im
		LEFT JOIN module_private_ports mpp ON mpp.module_id = im.module_id
		LEFT JOIN module_servers ms ON ms.module_id = im.module_id
		LEFT JOIN servers s ON s.id = ms.server_id
	`)
	if err != nil {
		return nil, fmt.Errorf("query installed_modules: %w", err)
	}
	defer rows.Close()

	installed := make(map[string]Status)
	for rows.Next() {
		var s Status
		var configJSON []byte
		if err := rows.Scan(&s.ModuleID, &s.Status, &configJSON, &s.ErrorMessage, &s.Visibility, &s.PrivatePort, &s.Server); err != nil {
			return nil, fmt.Errorf("scan installed_modules: %w", err)
		}
		if err := json.Unmarshal(configJSON, &s.Config); err != nil {
			return nil, fmt.Errorf("unmarshal config: %w", err)
		}
		installed[s.ModuleID] = s
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	result := make([]Status, 0, len(m.registry.List()))
	for _, manifest := range m.registry.List() {
		if s, ok := installed[manifest.ID]; ok {
			result = append(result, s)
		} else {
			result = append(result, Status{ModuleID: manifest.ID, Status: "not_installed", Config: map[string]string{}})
		}
	}
	return result, nil
}

// missingRequirement returns the first required module that isn't installed, or "".
func missingRequirement(requires []string, installed func(id string) bool) string {
	for _, id := range requires {
		if !installed(id) {
			return id
		}
	}
	return ""
}
