package modules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"it-platform/backend/internal/acme"
	"it-platform/backend/internal/proxy"
	"it-platform/backend/internal/syslog"
)

// dbCAStore keeps the platform's certificate authority in the database (see
// migration 0024), so it travels with backups.
type dbCAStore struct{ m *Manager }

func (s dbCAStore) Load(ctx context.Context) ([]byte, []byte, error) {
	var cert, key string
	err := s.m.db.QueryRow(ctx, `SELECT cert_pem, key_pem FROM platform_ca WHERE id = true`).Scan(&cert, &key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return []byte(cert), []byte(key), nil
}

func (s dbCAStore) Save(ctx context.Context, certPEM, keyPEM []byte) error {
	_, err := s.m.db.Exec(ctx, `INSERT INTO platform_ca (id, cert_pem, key_pem) VALUES (true, $1, $2) ON CONFLICT (id) DO NOTHING`, string(certPEM), string(keyPEM))
	return err
}

// dbCertStore keeps the uploaded / Let's Encrypt certificate in the database
// (platform_certs), so it is part of every backup.
type dbCertStore struct{ m *Manager }

func (s dbCertStore) LoadCert(ctx context.Context, id string) ([]byte, []byte, error) {
	var cert, key string
	err := s.m.db.QueryRow(ctx, `SELECT cert_pem, key_pem FROM platform_certs WHERE id = $1`, id).Scan(&cert, &key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return []byte(cert), []byte(key), nil
}

func (s dbCertStore) saveCert(ctx context.Context, id string, certPEM, keyPEM []byte) error {
	_, err := s.m.db.Exec(ctx, `
		INSERT INTO platform_certs (id, cert_pem, key_pem) VALUES ($1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET cert_pem = $2, key_pem = $3, updated_at = now()`, id, string(certPEM), string(keyPEM))
	return err
}

// Certificate modes: where HTTPS certificates come from.
const (
	CertLocal    = "local"     // the platform's own authority (devices install its certificate once)
	CertUpload   = "upload"    // a certificate the admin supplied
	CertACMEDNS  = "acme-dns"  // Let's Encrypt, proving the domain through DNS (no open ports)
	CertACMEHTTP = "acme-http" // Let's Encrypt, proving the domain over an open port 80
)

// initHTTPS loads the saved HTTPS settings into the proxy at start-up.
func (m *Manager) initHTTPS(ctx context.Context) error {
	m.proxy.SetCAStore(dbCAStore{m})
	var on bool
	mode := CertLocal
	if err := m.db.QueryRow(ctx, `SELECT https_enabled, cert_mode FROM platform_settings WHERE id = true`).Scan(&on, &mode); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("load https setting: %w", err)
	}
	m.proxy.SetHTTPS(on)
	m.setMode(mode)
	m.proxy.SetCertProvider(m.providerFor(mode))
	return nil
}

// providerFor is the certificate source for a mode.
func (m *Manager) providerFor(mode string) proxy.CertProvider {
	switch mode {
	case CertUpload:
		return proxy.NewStoredCerts(dbCertStore{m}, "upload")
	case CertACMEDNS, CertACMEHTTP:
		return &acme.Provider{Store: acmeStore{m}, Names: func(ctx context.Context) []string { return m.acmeNames(ctx, mode) }}
	default:
		return nil // the local authority
	}
}

// CertMode is where HTTPS certificates currently come from.
func (m *Manager) CertMode() string {
	m.certMu.RLock()
	defer m.certMu.RUnlock()
	if m.certMode == "" {
		return CertLocal
	}
	return m.certMode
}

// CertNames are the addresses a certificate has to cover for every service to
// work over HTTPS: the platform's own, and each address of every module in the
// catalog (installed or not — one installed later must work too).
func (m *Manager) CertNames() []string {
	names := []string{m.BaseDomain()}
	for _, man := range m.registry.List() {
		for _, r := range man.Routes {
			names = append(names, m.Hostname(man.ID, r.Name))
		}
	}
	return names
}

// CertDetails describes the certificate in use for the current mode, or nil
// (the local authority issues one per address, nothing to summarise).
func (m *Manager) CertDetails(ctx context.Context) (*proxy.CertInfo, error) {
	switch m.CertMode() {
	case CertUpload:
		return proxy.CertificateInfo(ctx, dbCertStore{m}, "upload")
	case CertACMEDNS, CertACMEHTTP:
		return proxy.CertificateInfo(ctx, dbCertStore{m}, "acme")
	}
	return nil, nil
}

// UseLocalAuthority switches back to certificates from the platform's own
// authority.
func (m *Manager) UseLocalAuthority(ctx context.Context) error {
	return m.setCertMode(ctx, CertLocal)
}

// UseUploadedCertificate checks and stores a certificate + key the admin
// supplied, then makes it the HTTPS certificate. The certificate must cover
// every address the platform serves (see CertNames); nothing is changed if it
// doesn't.
func (m *Manager) UseUploadedCertificate(ctx context.Context, certPEM, keyPEM []byte) (*proxy.CertInfo, error) {
	info, err := proxy.ValidateCertificate(certPEM, keyPEM, m.CertNames())
	if err != nil {
		return nil, err
	}
	if err := (dbCertStore{m}).saveCert(ctx, "upload", certPEM, keyPEM); err != nil {
		return nil, fmt.Errorf("save certificate: %w", err)
	}
	return info, m.setCertMode(ctx, CertUpload)
}

func (m *Manager) setCertMode(ctx context.Context, mode string) error {
	if _, err := m.db.Exec(ctx, `UPDATE platform_settings SET cert_mode = $1 WHERE id = true`, mode); err != nil {
		return fmt.Errorf("save certificate mode: %w", err)
	}
	previous := m.CertMode()
	m.setMode(mode)
	m.proxy.SetCertProvider(m.providerFor(mode))
	if m.proxy.HTTPS() {
		if err := m.ApplyHTTPS(ctx); err != nil {
			m.db.Exec(ctx, `UPDATE platform_settings SET cert_mode = $1 WHERE id = true`, previous)
			m.setMode(previous)
			m.proxy.SetCertProvider(m.providerFor(previous))
			m.ApplyHTTPS(ctx)
			return err
		}
	}
	return nil
}

// HTTPS reports whether the platform is served over HTTPS.
func (m *Manager) HTTPS() bool { return m.proxy.HTTPS() }

// CACertPEM is the certificate to install on devices so they trust the
// platform's HTTPS sites. Creates the authority the first time.
func (m *Manager) CACertPEM(ctx context.Context) ([]byte, error) {
	return m.proxy.CACertPEM(ctx)
}

// SetHTTPS switches HTTPS mode and rewrites the main site and every running
// module's nginx config to match. If rewriting fails part-way the setting is
// still saved: ApplyHTTPS (run at every start) finishes the job.
func (m *Manager) SetHTTPS(ctx context.Context, on bool) error {
	if on {
		// Create the authority before anything depends on it.
		if _, err := m.proxy.CACertPEM(ctx); err != nil {
			return err
		}
	}
	if _, err := m.db.Exec(ctx, `UPDATE platform_settings SET https_enabled = $1 WHERE id = true`, on); err != nil {
		return fmt.Errorf("save https setting: %w", err)
	}
	m.proxy.SetHTTPS(on)
	err := m.ApplyHTTPS(ctx)
	if err != nil && on {
		// Switching on failed (for instance Let's Encrypt refused): don't leave
		// the platform half-switched with no working certificate.
		m.db.Exec(ctx, `UPDATE platform_settings SET https_enabled = false WHERE id = true`)
		m.proxy.SetHTTPS(false)
		m.ApplyHTTPS(ctx)
	}
	return err
}

// ApplyHTTPS (re)writes the main site's and all running modules' nginx config
// for the current mode. In HTTPS mode this also renews certificates that are
// close to expiring, which is why it runs at every start.
func (m *Manager) ApplyHTTPS(ctx context.Context) error {
	// Every module is attempted whatever fails: an address left as it was may
	// be one without the access check an upgrade is meant to add.
	var failures []error
	if err := m.proxy.ApplyMainSite(ctx, m.BaseDomain()); err != nil {
		failures = append(failures, err)
	}
	rows, err := m.db.Query(ctx, `SELECT module_id, status FROM installed_modules WHERE status IN ('running', 'error') ORDER BY module_id`)
	if err != nil {
		return fmt.Errorf("list running modules: %w", err)
	}
	var ids []string
	for rows.Next() {
		var id, status string
		if err := rows.Scan(&id, &status); err != nil {
			rows.Close()
			return err
		}
		// A failed module gets its existing addresses rewritten (it may still
		// be running behind them), never new ones.
		if status == "running" || m.proxy.HasRoutes(id) {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		manifest, ok := m.registry.Get(id)
		if !ok {
			continue
		}
		// Module paths are rewritten too, so an upgrade brings an installed
		// module's addresses up to date without reinstalling.
		if len(manifest.PathRoutes) > 0 {
			if err := m.proxy.SetPathRoutes(ctx, id, m.pathRouteTargets(id, manifest.PathRoutes)); err != nil {
				failures = append(failures, fmt.Errorf("route %s paths: %w", id, err))
			}
		}
		if len(manifest.Routes) == 0 {
			continue
		}
		targets, err := m.routeTargets(ctx, id, manifest.Routes, manifest.NeedsTLS)
		if err == nil {
			err = m.proxy.SetRoutes(ctx, id, targets)
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("route %s: %w", id, err))
		}
	}
	return errors.Join(failures...)
}

// ApplyMainSite makes the platform's own address follow the saved domain and
// HTTPS mode (see proxy.Manager.ApplyMainSite).
func (m *Manager) ApplyMainSite(ctx context.Context) error {
	return m.proxy.ApplyMainSite(ctx, m.BaseDomain())
}

// CertExpiry is when the soonest-expiring certificate in use runs out; ok is
// false when HTTPS isn't in use.
func (m *Manager) CertExpiry() (notAfter time.Time, lifetime time.Duration, ok bool) {
	if !m.proxy.HTTPS() {
		return time.Time{}, 0, false
	}
	return m.proxy.CertExpiry()
}

func (m *Manager) setMode(mode string) {
	m.certMu.Lock()
	m.certMode = mode
	m.certMu.Unlock()
}

// ---- Let's Encrypt ----

// acmeStore keeps Let's Encrypt's settings, account and certificate in the
// database.
type acmeStore struct{ m *Manager }

func (s acmeStore) LoadConfig(ctx context.Context) (acme.Config, error) {
	var cfg acme.Config
	var creds string
	err := s.m.db.QueryRow(ctx, `SELECT email, challenge, dns_provider, dns_credentials, directory_url FROM acme_config WHERE id = true`).
		Scan(&cfg.Email, &cfg.Challenge, &cfg.DNSProvider, &creds, &cfg.DirectoryURL)
	if errors.Is(err, pgx.ErrNoRows) {
		return cfg, errors.New("Let's Encrypt isn't set up yet")
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal([]byte(creds), &cfg.DNSCredentials); err != nil {
		return cfg, fmt.Errorf("read DNS credentials: %w", err)
	}
	cfg.Webroot = s.m.proxy.ACMEWebroot()
	return cfg, nil
}

func (s acmeStore) LoadAccountKey(ctx context.Context) ([]byte, error) {
	var key string
	err := s.m.db.QueryRow(ctx, `SELECT account_key FROM acme_config WHERE id = true`).Scan(&key)
	if errors.Is(err, pgx.ErrNoRows) || key == "" {
		return nil, nil
	}
	return []byte(key), err
}

func (s acmeStore) SaveAccountKey(ctx context.Context, key []byte) error {
	_, err := s.m.db.Exec(ctx, `UPDATE acme_config SET account_key = $1 WHERE id = true`, string(key))
	return err
}

func (s acmeStore) LoadCert(ctx context.Context) ([]byte, []byte, error) {
	return dbCertStore(s).LoadCert(ctx, "acme")
}

func (s acmeStore) SaveCert(ctx context.Context, certPEM, keyPEM []byte) error {
	return dbCertStore(s).saveCert(ctx, "acme", certPEM, keyPEM)
}

func (s acmeStore) RecordResult(ctx context.Context, failure string) {
	s.m.db.Exec(ctx, `UPDATE acme_config SET last_error = $1, last_attempt_at = now() WHERE id = true`, failure)
	if failure != "" {
		syslog.Error("platform", "Let's Encrypt: %s", failure)
	}
}

// acmeNames are the addresses the Let's Encrypt certificate must cover.
//
// By DNS: wildcards, so one certificate covers every module — including
// ones installed later — with no new request: the platform's own address,
// *.address, and *.<module>.address for modules that have named sub-addresses
// (a wildcard only reaches one level).
//
// By open port: every address explicitly (there are no wildcards over HTTP),
// for the modules that are installed.
func (m *Manager) acmeNames(ctx context.Context, mode string) []string {
	domain := m.BaseDomain()
	names := []string{domain}
	if mode == CertACMEDNS {
		names = append(names, "*."+domain)
		for _, man := range m.registry.List() {
			for _, r := range man.Routes {
				if r.Name != "" {
					names = append(names, "*."+man.ID+"."+domain)
					break
				}
			}
		}
		return names
	}
	rows, err := m.db.Query(ctx, `SELECT module_id FROM installed_modules WHERE status = 'running'`)
	if err != nil {
		return names
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if rows.Scan(&id) != nil {
			continue
		}
		if man, ok := m.registry.Get(id); ok {
			for _, r := range man.Routes {
				names = append(names, m.Hostname(id, r.Name))
			}
		}
	}
	return names
}

// LetsEncryptSettings is what the admin enters to use Let's Encrypt.
type LetsEncryptSettings struct {
	Email          string
	Challenge      string // acme.DNS or acme.HTTP
	DNSProvider    string
	DNSCredentials map[string]string
	// DirectoryURL is only for tests and for a customer's own ACME service.
	DirectoryURL string
}

// UseLetsEncrypt saves the settings, gets a certificate right away (so a wrong
// token or an unreachable port shows up now, not at the first renewal), and
// only then makes Let's Encrypt the certificate source. If it fails nothing
// changes except that the failure is recorded and returned.
func (m *Manager) UseLetsEncrypt(ctx context.Context, set LetsEncryptSettings) error {
	if set.Challenge != acme.DNS && set.Challenge != acme.HTTP {
		return errors.New(`challenge must be "dns" or "http"`)
	}
	if strings.TrimSpace(set.Email) == "" || !strings.Contains(set.Email, "@") {
		return errors.New("an email address is needed — Let's Encrypt uses it to warn about problems")
	}
	if set.Challenge == acme.DNS {
		info, ok := acme.ProviderByID(set.DNSProvider)
		if !ok {
			return fmt.Errorf("choose your DNS provider")
		}
		_ = info
	}
	creds := set.DNSCredentials
	if set.Challenge == acme.DNS {
		// Blank means "keep what is saved" — the screen never gets the saved
		// values back, so leaving a field empty shouldn't wipe it.
		creds = m.mergeCredentials(ctx, set.DNSProvider, creds)
	} else {
		creds = map[string]string{}
	}
	credJSON, _ := json.Marshal(creds)
	if _, err := m.db.Exec(ctx, `
		INSERT INTO acme_config (id, email, challenge, dns_provider, dns_credentials, directory_url)
		VALUES (true, $1, $2, $3, $4, $5)
		ON CONFLICT (id) DO UPDATE SET email = $1, challenge = $2, dns_provider = $3, dns_credentials = $4, directory_url = $5`,
		strings.TrimSpace(set.Email), set.Challenge, set.DNSProvider, string(credJSON), set.DirectoryURL); err != nil {
		return fmt.Errorf("save Let's Encrypt settings: %w", err)
	}

	mode := CertACMEDNS
	if set.Challenge == acme.HTTP {
		mode = CertACMEHTTP
	}
	p := m.providerFor(mode).(*acme.Provider)
	if err := p.Renew(ctx); err != nil {
		return err
	}
	return m.setCertMode(ctx, mode)
}

// mergeCredentials fills blanks in creds from the saved ones for the same
// provider.
func (m *Manager) mergeCredentials(ctx context.Context, provider string, creds map[string]string) map[string]string {
	out := map[string]string{}
	var savedProvider, savedJSON string
	if m.db.QueryRow(ctx, `SELECT dns_provider, dns_credentials FROM acme_config WHERE id = true`).Scan(&savedProvider, &savedJSON) == nil && savedProvider == provider {
		json.Unmarshal([]byte(savedJSON), &out)
	}
	for k, v := range creds {
		if strings.TrimSpace(v) != "" {
			out[k] = v
		}
	}
	return out
}

// LetsEncryptStatus is what the settings screen shows about Let's Encrypt.
type LetsEncryptStatus struct {
	Email       string     `json:"email"`
	Challenge   string     `json:"challenge"`
	DNSProvider string     `json:"dns_provider"`
	SavedFields []string   `json:"saved_fields"` // credentials that are saved (never their values)
	LastError   string     `json:"last_error,omitempty"`
	LastAttempt *time.Time `json:"last_attempt,omitempty"`
}

// LetsEncrypt returns the saved settings' status, or nil if never set up.
func (m *Manager) LetsEncrypt(ctx context.Context) *LetsEncryptStatus {
	var st LetsEncryptStatus
	var creds string
	err := m.db.QueryRow(ctx, `SELECT email, challenge, dns_provider, dns_credentials, last_error, last_attempt_at FROM acme_config WHERE id = true`).
		Scan(&st.Email, &st.Challenge, &st.DNSProvider, &creds, &st.LastError, &st.LastAttempt)
	if err != nil {
		return nil
	}
	saved := map[string]string{}
	json.Unmarshal([]byte(creds), &saved)
	for k, v := range saved {
		if v != "" {
			st.SavedFields = append(st.SavedFields, k)
		}
	}
	sort.Strings(st.SavedFields)
	return &st
}

// LetsEncryptFailure is the last renewal failure, "" when the last attempt
// worked or Let's Encrypt isn't in use.
func (m *Manager) LetsEncryptFailure(ctx context.Context) string {
	if mode := m.CertMode(); mode != CertACMEDNS && mode != CertACMEHTTP {
		return ""
	}
	if st := m.LetsEncrypt(ctx); st != nil {
		return st.LastError
	}
	return ""
}
