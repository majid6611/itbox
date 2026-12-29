package api

import (
	"context"
	"log"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/singleflight"

	"it-platform/backend/internal/access"
	"it-platform/backend/internal/audit"
	"it-platform/backend/internal/auth"
	"it-platform/backend/internal/docker"
	"it-platform/backend/internal/employee"
	"it-platform/backend/internal/filebrowser"
	"it-platform/backend/internal/modules"
	"it-platform/backend/internal/ratelimit"
	"it-platform/backend/internal/servers"
	"it-platform/backend/internal/syslog"
)

type Server struct {
	// DefaultLanguage is what the installer chose (DEFAULT_LANGUAGE).
	DefaultLanguage string
	// UpdateRepo is the GitHub repository new releases come from; "" turns
	// updating from the panel off.
	UpdateRepo     string
	updateMu       sync.Mutex // guards latest and latestAt
	latest         string
	latestAt       time.Time
	startingUpdate atomic.Bool
	reportKick     chan struct{}     // wakes the support reporter after a health change
	accessRun      accessRunner      // Docker for support access; tests swap it
	accessAudit    func(audit.Entry) // who connected; tests swap it, otherwise Audit
	code           accessMemory      // the live support-access code, memory only
	portalHealth   singleflight.Group
	fileIdxOnce    sync.Once // the web file browser's shared search index
	fileIdx        *filebrowser.Index
	officeOnce     sync.Once // the Office module's editor
	officeSvc      *officeService
	recoveryMu     sync.Mutex // exclude module recovery during full database replacement
	// One backup or restore owns the destination until it finishes.
	runMu    sync.Mutex
	runDone  chan struct{}
	stopping bool
	workers  context.Context

	// Calendar invitations: whose calendar changed in their own calendar app
	// and still needs reading, and a lock so passes don't overlap.
	changedMu   sync.Mutex
	changed     map[string]bool
	changedKick chan struct{}
	inviteMu    sync.Mutex

	Auth     *auth.Service
	Employee *employee.Service
	// Access says which modules a person's groups allow; nil allows all.
	Access *access.Checker
	// Swapped by tests; nil means the real directory, modules and Docker.
	groupLister            access.GroupLister
	installedAccessModules func(context.Context) ([]accessModule, error)
	restartChat            func(context.Context) error
	Docker                 *docker.Client
	Modules                *modules.Manager
	// Servers are the second servers some modules can run on.
	Servers   *servers.Service
	Registry  *modules.Registry
	DB        *pgxpool.Pool
	Audit     *audit.Service
	SystemLog *syslog.Service

	// DatabaseURL is handed to the throwaway containers that dump and
	// restore the platform database for backups.
	DatabaseURL string

	// SnapshotDir holds safety dumps taken before anything that could
	// lose data (see db.Snapshot).
	SnapshotDir string

	// GatewayContainerName is the internal VPN gateway's fixed container
	// name (see docker-compose.yaml's internal-gateway service) — needed
	// to `docker exec` its one-time NetBird enrollment.
	GatewayContainerName string

	// MonitorURL is the vendor endpoint for monitoring reports (see report.go).
	MonitorURL string

	// Separate limiters for the two login endpoints — kept apart so a
	// flood of failed employee logins (a much larger, less trusted
	// population) can never eat into the admin login's own budget.
	adminLoginLimiter    *ratelimit.Limiter
	employeeLoginLimiter *ratelimit.Limiter
}

const sessionCookieName = "itp_session"

// apiConfig is huma.DefaultConfig minus its automatic $schema-field/Link-
// header transformer — that transformer guesses the response scheme from
// a hardcoded "https unless the Host is literally localhost/127.0.0.1"
// rule (confirmed by reading huma's own SchemaLinkTransformer.Transform),
// which is wrong for this platform's actual deployment shape: a real
// domain or IP, served over plain HTTP behind nginx, with no TLS on the
// core app itself (see NeedsTLS's doc comment — that's a per-module
// exception, not the platform default). The result was every response
// carrying a $schema URL starting "https://" that nothing actually
// serves. The feature itself (editor/tooling schema hints) has no real
// audience for this platform, so dropping it outright is simpler than
// trying to out-guess the scheme correctly in every deployment shape.
func apiConfig() huma.Config {
	config := huma.DefaultConfig("ITBOX API", "0.1.0")
	config.CreateHooks = nil
	config.Transformers = append(config.Transformers, emptyLists)
	return config
}

// loginRateLimit is shared by both login endpoints — 10 failed attempts
// per IP in a 15-minute window. Generous enough that a real person
// mistyping their password a few times never gets caught by it, tight
// enough to make brute-forcing either a bcrypt-hashed admin password or an
// LDAP one impractical.
const (
	loginRateLimitMax    = 10
	loginRateLimitWindow = 15 * time.Minute
)

func NewRouter(s *Server) http.Handler {
	router := chi.NewMux()
	// Before any route is registered, so it covers the raw upload route too.
	router.Use(s.accessMiddleware)
	api := humachi.New(router, apiConfig())

	s.adminLoginLimiter = ratelimit.New(loginRateLimitMax, loginRateLimitWindow)
	s.employeeLoginLimiter = ratelimit.New(loginRateLimitMax, loginRateLimitWindow)

	api.UseMiddleware(s.auditMiddleware)

	registerHealth(api, s)
	registerHealthReport(api, s)
	registerHealthHistory(api, s)
	registerLicence(api, s)
	registerSupportAccess(api, s)
	registerBilling(api, s)
	registerTickets(api, s)
	registerAuth(api, s)
	registerLanguage(api, s)
	registerDarkMode(api, s)
	registerPlatformUpdate(api, s)
	registerModules(api, s)
	registerServers(api, s)
	router.Get("/api/join/script", s.serveJoinScript)
	router.Post("/api/join", s.handleJoin)
	registerUsers(api, s)
	registerGroups(api, s)
	registerAccess(api, s)
	registerVpn(api, s)
	registerOfficeNetwork(api, s)
	registerVpnInternet(api, s)
	registerSettings(api, s)
	registerBackup(api, s)
	registerComputeMesh(api, s)
	registerCalendar(api, s)
	registerContacts(api, s)
	registerCalendarSettings(api, s)
	registerPortal(api, s)
	registerFiles(api, s)
	registerOffice(api, s)
	router.Put("/api/portal/files/upload", s.handleFileUpload)
	// Asked by nginx before it passes a request to a module (see
	// module_access.go). nginx always asks with GET, whatever the request.
	router.Get("/api/internal/access", s.handleAccessCheck)
	// Called by ONLYOFFICE, not by a browser: each request carries its own signature.
	router.Get("/api/office/file", func(w http.ResponseWriter, r *http.Request) { s.office().serveFile(w, r) })
	router.Post("/api/office/callback", func(w http.ResponseWriter, r *http.Request) { s.office().serveCallback(w, r) })
	registerVpnPortal(api, s)
	registerAudit(api, s)
	registerSystemLog(api, s)
	registerModuleLogs(api, s)
	registerDiagnostics(api, s)

	// A login cookie is also sent by other "same site" pages, which at a
	// nip.io address means anyone's. Browsers may change things only from the
	// platform's own pages; programs that send no Origin are unaffected.
	return http.NewCrossOriginProtection().Handler(router)
}

// StartBackground starts maintenance once, before the listener accepts
// requests. Constructing a router alone must not run jobs or change data.
func (s *Server) StartBackground(ctx context.Context) {
	s.workers = ctx
	s.reportKick = make(chan struct{}, 1) // before the watcher and the reporter start
	s.startBackupScheduler(ctx)
	s.startInviteSync(ctx)
	s.Audit.StartPruning(ctx)
	s.SystemLog.StartPruning(ctx)
	s.startHealthWatch(ctx)
	s.startSampler(ctx)
	s.startTrashPurge(ctx)
	s.startOfficeAutosave(ctx)
	s.rolloutTrashRule(ctx)
	s.startReporter(ctx)
	s.startAccessWatch(ctx)
	s.startVpnWatch(ctx)
	s.startUpdateWatch(ctx)
	s.startLockoutPolicy(ctx)
}

// Background work survives the request that launched it but stops with the server.
func (s *Server) workerContext() context.Context {
	if s.workers == nil {
		return context.Background()
	}
	return s.workers
}

func waitForRetry(ctx context.Context, delay time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(delay):
		return true
	}
}

// secureCookie reports whether a Set-Cookie response should carry the
// Secure attribute. Nothing in this platform terminates TLS today (nginx
// listens on plain HTTP — see docker-compose.yaml/nginx/), so this is
// always false right now, which is correct: a browser silently refuses to
// even store a Secure cookie sent over plain HTTP, so hardcoding Secure:
// true today would just break every login. If TLS is ever added in front
// of nginx, whatever terminates it needs to set X-Forwarded-Proto: https
// on the way in (standard practice) for this to start actually applying
// the protection — see also proto binding on the login/logout inputs.
func secureCookie(forwardedProto string) bool {
	return forwardedProto == "https"
}

// rateLimitKey turns the X-Real-IP nginx sets (see proxy/nginx.go) into a
// rate-limiter key, falling back to a shared bucket if it's ever missing
// (e.g. a direct request that bypassed nginx) — degrades to one shared
// limit rather than silently disabling rate limiting altogether.
func rateLimitKey(clientIP string) string {
	if clientIP == "" {
		return "unknown"
	}
	return clientIP
}

// internalError logs the real cause server-side and returns a generic 500
// to the client — the raw error text (a DB/LDAP/Docker driver message) can
// reveal internal infrastructure details and has no reason to leave this
// process for a failure the caller didn't cause. Use this instead of
// huma.Error500InternalServerError(msg, err) everywhere; that form puts
// err.Error() directly in the HTTP response body.
func internalError(msg string, err error) huma.StatusError {
	log.Printf("%s: %v", msg, err)
	syslog.Error("platform", msg+": %v", err) // msg is wording from the code
	return huma.Error500InternalServerError(msg)
}

// requireAuth validates a session cookie value, returning the admin's
// email or a 401 huma error. Protected endpoint Input structs should embed
// a `SessionToken string `cookie:"itp_session"“ field and call this first.
func (s *Server) requireAuth(ctx context.Context, sessionToken string) (string, error) {
	if sessionToken == "" {
		return "", huma.Error401Unauthorized("not authenticated")
	}
	email, err := s.Auth.ValidateSession(ctx, sessionToken)
	if err != nil {
		return "", huma.Error401Unauthorized("not authenticated")
	}
	return email, nil
}
