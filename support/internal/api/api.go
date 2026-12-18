// Package api is the HTTP side of support-server. Installs talk to /api/*
// with their licence key; the support team uses /admin/* behind a password.
package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"it-platform/support/internal/store"
)

//go:embed index.html
var indexHTML []byte

const (
	maxReportBytes = 1 << 20
	sessionTTL     = 12 * time.Hour
	cookieName     = "support_session"
	offlineAfter   = 20 * time.Minute // installs report every 5 minutes

	// An install is accepted at most this often. Platforms send every 5
	// minutes, so 4 leaves room for timing jitter but stops a misbehaving
	// or hostile client from flooding the receiver.
	minReportGap = 4 * time.Minute

	// One licence runs one live install. A different install may take the
	// licence over once the current one has been quiet this long (three
	// missed reports) — which is what a reinstall looks like.
	takeoverAfter = 15 * time.Minute
	minFileGap    = time.Minute
)

type Server struct {
	st                                *store.Store
	password                          string
	reportGap, fileGap                time.Duration // minimum time between one install's reports / files
	alertHook                         string
	stripeKey, stripeHook, stripeBase string                                       // Stripe secret key, webhook signing secret, API address (tests point it elsewhere)
	publicURL                         string                                       // this receiver's public address, for Stripe's return pages
	taxBP                             int                                          // default tax in basis points
	currency                          string                                       // lowercase ISO code of every invoice
	sshJump                           string                                       // user@host support jumps through to reach tunnel ports (shown in the connect command)
	relayToken                        string                                       // lets the relay read the live tunnel logins; empty turns that route off
	send                              func(ctx context.Context, text string) error // delivers an alert; swapped in tests
	secret                            []byte
	now                               func() time.Time

	mu       sync.Mutex
	failures []time.Time // recent failed logins, for a global brake
	badCodes []time.Time // recent wrong support-access codes, same idea
}

// Options are the receiver's switches.
type Options struct {
	// NoRateLimit turns off the per-install minimum gaps. It exists only so
	// the browser test can send reports in quick succession and must never be
	// set in production.
	NoRateLimit bool
	// AlertWebhook is a Slack- or Discord-style webhook that is told when an
	// install turns bad or offline, and when it recovers. Empty means no alerts.
	AlertWebhook string
	// RelayToken is the secret the support relay presents to fetch the live
	// tunnel logins. Empty switches the relay route off.
	RelayToken string
	// SSHJump is the user@host that reaches the relay's loopback tunnel ports;
	// it goes into the connect command shown to support. Optional.
	SSHJump string

	// Billing. Without a Stripe key invoices still work; clients are told to
	// contact support to pay and support can record payments by hand.
	StripeKey, StripeWebhookSecret string
	StripeBase                     string // tests only
	PublicURL                      string // default https://itboxmonitor.yycit.net
	TaxPercent                     float64
	Currency                       string // default cad
}

// New builds the receiver's handler and, when a webhook is set, starts the
// alert checker for the life of the process.
func New(st *store.Store, password string, opts Options) http.Handler {
	s := newServer(st, password, time.Now)
	if opts.NoRateLimit {
		s.reportGap, s.fileGap = 0, 0
	}
	s.alertHook = opts.AlertWebhook
	s.relayToken = opts.RelayToken
	s.sshJump = opts.SSHJump
	s.stripeKey, s.stripeHook, s.stripeBase = opts.StripeKey, opts.StripeWebhookSecret, opts.StripeBase
	if opts.PublicURL != "" {
		s.publicURL = opts.PublicURL
	}
	if opts.Currency != "" {
		s.currency = strings.ToLower(opts.Currency)
	}
	s.taxBP = int(math.Round(opts.TaxPercent * 100))
	s.startAlerts()
	return s.routes()
}

func newServer(st *store.Store, password string, now func() time.Time) *Server {
	sum := sha256.Sum256([]byte("support-session:" + password))
	return &Server{st: st, password: password, secret: sum[:], now: now, reportGap: minReportGap, fileGap: minFileGap, send: nil,
		publicURL: "https://itboxmonitor.yycit.net", currency: "cad", taxBP: 500}
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	// installs
	mux.HandleFunc("GET /api/licence", s.checkLicence)
	mux.HandleFunc("POST /api/report", s.report)
	mux.HandleFunc("POST /api/support-file", s.supportFile)
	// support team
	mux.HandleFunc("POST /api/access/open", s.accessOpen)
	mux.HandleFunc("GET /api/access", s.accessState)
	mux.HandleFunc("POST /api/access/close", s.accessClose)
	mux.HandleFunc("GET /relay/api/tunnels", s.relayTunnels)
	mux.HandleFunc("GET /api/tickets", s.clientTickets)
	mux.HandleFunc("POST /api/tickets", s.clientNewTicket)
	mux.HandleFunc("POST /api/tickets/{id}/messages", s.clientTicketReply)
	mux.HandleFunc("GET /api/invoices", s.clientInvoices)
	mux.HandleFunc("POST /api/invoices/{id}/pay", s.clientPay)
	mux.HandleFunc("POST /api/stripe/webhook", s.stripeWebhook)
	mux.HandleFunc("GET /paid", s.paidPage)
	mux.HandleFunc("GET /pay-cancelled", s.paidPage)

	mux.HandleFunc("GET /{$}", s.page)
	mux.HandleFunc("POST /admin/api/login", s.login)
	mux.HandleFunc("POST /admin/api/logout", s.logout)
	mux.HandleFunc("GET /admin/api/installs", s.admin(s.listInstalls))
	mux.HandleFunc("GET /admin/api/installs/{id}", s.admin(s.getInstall))
	mux.HandleFunc("GET /admin/api/installs/{id}/logs", s.admin(s.installLogs))
	mux.HandleFunc("GET /admin/api/installs/{id}/history", s.admin(s.installHistory))
	mux.HandleFunc("GET /admin/api/files/{id}", s.admin(s.getFile))
	mux.HandleFunc("GET /admin/api/licences", s.admin(s.listLicences))
	mux.HandleFunc("POST /admin/api/licences", s.admin(s.createLicence))
	mux.HandleFunc("POST /admin/api/licences/{id}/revoke", s.admin(s.revokeLicence))
	mux.HandleFunc("GET /admin/api/access", s.admin(s.accessList))
	mux.HandleFunc("POST /admin/api/access/claim", s.admin(s.accessClaim))
	mux.HandleFunc("GET /admin/api/access/{id}", s.admin(s.accessConnection))
	mux.HandleFunc("POST /admin/api/access/{id}/close", s.admin(s.accessCloseByID))
	mux.HandleFunc("GET /admin/api/tickets", s.admin(s.adminTickets))
	mux.HandleFunc("POST /admin/api/tickets/{id}/reply", s.admin(s.adminTicketReply))
	mux.HandleFunc("POST /admin/api/tickets/{id}/close", s.admin(s.adminTicketStatus("closed")))
	mux.HandleFunc("POST /admin/api/tickets/{id}/reopen", s.admin(s.adminTicketStatus("open")))
	mux.HandleFunc("GET /admin/api/billing", s.admin(s.adminBilling))
	mux.HandleFunc("GET /admin/api/invoices", s.admin(s.adminInvoices))
	mux.HandleFunc("POST /admin/api/invoices", s.admin(s.adminCreateInvoice))
	mux.HandleFunc("POST /admin/api/invoices/{id}/void", s.admin(s.adminVoidInvoice))
	mux.HandleFunc("POST /admin/api/invoices/{id}/paid", s.admin(s.adminMarkPaid))
	mux.HandleFunc("GET /admin/api/payments", s.admin(s.adminPayments))
	mux.HandleFunc("GET /admin/api/alerts", s.admin(s.alertsStatus))
	mux.HandleFunc("POST /admin/api/alerts/test", s.admin(s.alertsTest))
	return secure(mux)
}

func secure(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
		w.Header().Set("Cache-Control", "no-store")
		h.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// ---- installs ----

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

// licenceID authenticates an install request, answering 401 itself when the
// key is missing, unknown or revoked.
func (s *Server) licenceID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	key := bearer(r)
	if key == "" {
		fail(w, http.StatusUnauthorized, "licence key required")
		return 0, false
	}
	id, err := s.st.CheckKey(key)
	if errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusUnauthorized, "licence key not recognised")
		return 0, false
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "try again later")
		return 0, false
	}
	return id, true
}

func (s *Server) checkLicence(w http.ResponseWriter, r *http.Request) {
	lid, ok := s.licenceID(w, r)
	if !ok {
		return
	}
	// A platform entering its key says who it is, so a key that is busy
	// elsewhere is refused at entry rather than at the first report.
	if id := r.Header.Get("X-Install-Id"); id != "" && validInstallID(id) {
		if inUse(w, s.st.LicenceFree(lid, id, s.now(), takeoverAfter)) {
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"valid": true})
}

// inUse answers 403 with the wait when err says another install holds the
// licence, and reports whether it did.
func inUse(w http.ResponseWriter, err error) bool {
	var u *store.InUse
	if !errors.As(err, &u) {
		return false
	}
	secs := int(u.Wait.Seconds()) + 1
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	writeJSON(w, http.StatusForbidden, map[string]any{"error": "licence in use by another installation", "retry_after": secs})
	return true
}

type reportIn struct {
	InstallID       string          `json:"install_id"`
	PlatformVersion string          `json:"platform_version"`
	Machine         json.RawMessage `json:"machine"`
	Checks          json.RawMessage `json:"checks"`
	Modules         json.RawMessage `json:"modules"`
	Logs            []store.LogLine `json:"logs"`
}

func validInstallID(id string) bool {
	if len(id) < 8 || len(id) > 64 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return true
}

func rawOr(m json.RawMessage, def string) string {
	if len(m) == 0 || string(m) == "null" {
		return def
	}
	return string(m)
}

func (s *Server) report(w http.ResponseWriter, r *http.Request) {
	lid, ok := s.licenceID(w, r)
	if !ok {
		return
	}
	var in reportIn
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxReportBytes))
	if err := dec.Decode(&in); err != nil || !validInstallID(in.InstallID) {
		fail(w, http.StatusBadRequest, "not a valid report")
		return
	}
	if len(in.Logs) > 500 {
		in.Logs = in.Logs[:500]
	}
	for i := range in.Logs {
		l := &in.Logs[i]
		if l.Level != "warn" && l.Level != "error" {
			l.Level = "warn"
		}
		l.Source, l.Message = clip(l.Source, 100), clip(l.Message, 4000)
	}
	var mach struct {
		CPU  float64 `json:"cpu_pct"`
		Mem  float64 `json:"mem_pct"`
		Disk float64 `json:"disk_pct"`
		Load float64 `json:"load1"`
	}
	_ = json.Unmarshal(in.Machine, &mach)
	err := s.st.SaveReport(lid, store.Report{
		Sample:    store.Sample{CPU: mach.CPU, Mem: mach.Mem, Disk: mach.Disk, Load1: mach.Load},
		InstallID: in.InstallID, Version: clip(in.PlatformVersion, 40),
		Machine: rawOr(in.Machine, "{}"), Checks: rawOr(in.Checks, "[]"), Modules: rawOr(in.Modules, "[]"),
		Logs: in.Logs,
	}, s.now(), s.reportGap, takeoverAfter)
	if inUse(w, err) || tooSoon(w, err) {
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "try again later")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// tooSoon answers 429 with Retry-After when err says the install sent again
// before its minimum gap, and reports whether it did.
func tooSoon(w http.ResponseWriter, err error) bool {
	var ts *store.TooSoon
	if !errors.As(err, &ts) {
		return false
	}
	secs := int(ts.Wait.Seconds()) + 1
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "sent too soon", "retry_after": secs})
	return true
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func (s *Server) supportFile(w http.ResponseWriter, r *http.Request) {
	lid, ok := s.licenceID(w, r)
	if !ok {
		return
	}
	installID := r.Header.Get("X-Install-Id")
	if !validInstallID(installID) {
		fail(w, http.StatusBadRequest, "install id required")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, store.MaxFileBytes))
	if err != nil || len(body) == 0 {
		fail(w, http.StatusRequestEntityTooLarge, "file is empty or too large")
		return
	}
	err = s.st.SaveFile(lid, installID, body, s.now(), s.fileGap, takeoverAfter)
	if inUse(w, err) || tooSoon(w, err) {
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "try again later")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- support team ----

func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(indexHTML)
}

func (s *Server) sign(exp int64) string {
	msg := strconv.FormatInt(exp, 10)
	m := hmac.New(sha256.New, s.secret)
	m.Write([]byte(msg))
	return msg + "." + hex.EncodeToString(m.Sum(nil))
}

func (s *Server) validSession(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	exp, _, ok := strings.Cut(c.Value, ".")
	n, err := strconv.ParseInt(exp, 10, 64)
	if !ok || err != nil || n < s.now().Unix() {
		return false
	}
	return hmac.Equal([]byte(c.Value), []byte(s.sign(n)))
}

func (s *Server) admin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.validSession(r) {
			fail(w, http.StatusUnauthorized, "sign in")
			return
		}
		if r.Method == http.MethodPost && r.Header.Get("X-Requested-With") != "support" {
			fail(w, http.StatusForbidden, "missing header") // blocks cross-site form posts
			return
		}
		h(w, r)
	}
}

// locked is a global brake: five failed sign-ins in a minute pause all
// sign-ins for the rest of that minute. Simple, and enough for one password.
func (s *Server) locked() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	cut := s.now().Add(-time.Minute)
	kept := s.failures[:0]
	for _, t := range s.failures {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	s.failures = kept
	return len(kept) >= 5
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Requested-With") != "support" {
		fail(w, http.StatusForbidden, "missing header")
		return
	}
	if s.locked() {
		fail(w, http.StatusTooManyRequests, "too many attempts, wait a minute")
		return
	}
	var in struct{ Password string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil ||
		subtle.ConstantTimeCompare([]byte(in.Password), []byte(s.password)) != 1 {
		s.mu.Lock()
		s.failures = append(s.failures, s.now())
		s.mu.Unlock()
		fail(w, http.StatusUnauthorized, "wrong password")
		return
	}
	exp := s.now().Add(sessionTTL)
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: s.sign(exp.Unix()), Path: "/", Expires: exp, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type installOut struct {
	store.Install
	Status  string          `json:"status"` // ok, warn, bad, offline, revoked
	Reason  string          `json:"reason"`
	Machine json.RawMessage `json:"machine"`
	Checks  json.RawMessage `json:"checks"`
	Modules json.RawMessage `json:"modules"`
}

// summarise turns what an install last reported into one status the support
// team can sort by: revoked, offline (silent too long), bad (a failed check),
// warn (a warning check or errors in the last day) or ok.
func (s *Server) summarise(x store.Install) installOut {
	o := installOut{Install: x, Machine: json.RawMessage(x.Machine), Checks: json.RawMessage(x.Checks), Modules: json.RawMessage(x.Modules)}
	var checks []struct{ Name, Status, Detail string }
	_ = json.Unmarshal([]byte(x.Checks), &checks)
	o.Status = "ok"
	for _, c := range checks {
		if c.Status == "bad" {
			o.Status, o.Reason = "bad", c.Name+": "+c.Detail
			break
		}
		if c.Status == "warn" && o.Status == "ok" {
			o.Status, o.Reason = "warn", c.Name+": "+c.Detail
		}
	}
	if o.Status == "ok" && x.Errors24h > 0 {
		o.Status, o.Reason = "warn", strconv.Itoa(x.Errors24h)+" errors in the last 24 hours"
	}
	if t, err := time.Parse(store.TimeFmt, x.LastSeen); err == nil && s.now().Sub(t) > offlineAfter {
		o.Status, o.Reason = "offline", "no report since "+x.LastSeen
	}
	if x.Replaced {
		o.Status, o.Reason = "replaced", "a newer install now uses this licence"
	}
	if x.Revoked {
		o.Status, o.Reason = "revoked", "licence revoked"
	}
	return o
}

func (s *Server) listInstalls(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.Installs(strings.TrimSpace(r.URL.Query().Get("q")), s.now())
	if err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}
	out := make([]installOut, 0, len(list))
	for _, x := range list {
		o := s.summarise(x)
		o.Checks, o.Modules = nil, nil // the list stays light; machine is small and shown per row
		out = append(out, o)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getInstall(w http.ResponseWriter, r *http.Request) {
	x, err := s.st.Install(r.PathValue("id"), s.now())
	if errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "no such install")
		return
	} else if err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}
	files, err := s.st.Files(x.InstallID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"install": s.summarise(x), "files": files})
}

func (s *Server) installLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	logs, err := s.st.Logs(r.PathValue("id"), q.Get("level"), strings.TrimSpace(q.Get("q")), limit)
	if err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}
	writeJSON(w, http.StatusOK, logs)
}

func (s *Server) installHistory(w http.ResponseWriter, r *http.Request) {
	hours, _ := strconv.Atoi(r.URL.Query().Get("hours"))
	if hours < 1 || hours > store.SampleKeepDays*24 {
		hours = 24
	}
	h, err := s.st.History(r.PathValue("id"), hours, s.now())
	if err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}
	writeJSON(w, http.StatusOK, h)
}

func (s *Server) getFile(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	b, err := s.st.File(id)
	if errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "no such file")
		return
	} else if err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="support-file-`+strconv.FormatInt(id, 10)+`.txt"`)
	_, _ = w.Write(b)
}

func (s *Server) listLicences(w http.ResponseWriter, r *http.Request) {
	l, err := s.st.Licences()
	if err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}
	writeJSON(w, http.StatusOK, l)
}

func (s *Server) createLicence(w http.ResponseWriter, r *http.Request) {
	var in struct{ Customer string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil || strings.TrimSpace(in.Customer) == "" || len(in.Customer) > 100 {
		fail(w, http.StatusBadRequest, "customer name required")
		return
	}
	l, key, err := s.st.CreateLicence(strings.TrimSpace(in.Customer), s.now())
	if err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"licence": l, "key": key}) // the only time the key is shown
}

func (s *Server) revokeLicence(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := s.st.RevokeLicence(id, s.now()); errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "no such active licence")
		return
	} else if err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
