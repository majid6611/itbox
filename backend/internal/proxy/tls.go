package proxy

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// The platform signs its own HTTPS certificates. One local certificate
// authority (CA) is created the first time one is needed; every vhost gets
// a certificate issued by it. An admin installs the CA certificate on
// devices once (Settings offers it for download) and every module site then
// opens without a browser warning — instead of one warning per module.
//
// The CA (certificate and private key) lives in the database through a
// CAStore, so it is included in the platform backup and survives a restore
// onto a new server — devices that already trust it keep trusting it. The
// per-vhost certificates are derived data under confDir/tls and are simply
// re-issued when missing.

const (
	// Apple devices refuse server certificates valid for longer than 825
	// days, even ones issued by a CA the user installed. Stay well under.
	leafValidity = 700 * 24 * time.Hour
	// Re-issue a certificate that expires within this long.
	leafRenewBefore = 60 * 24 * time.Hour
	caValidity      = 20 * 365 * 24 * time.Hour
)

// CAStore persists the CA. Load returns nil slices (and no error) when no CA
// has been created yet.
type CAStore interface {
	Load(ctx context.Context) (certPEM, keyPEM []byte, err error)
	Save(ctx context.Context, certPEM, keyPEM []byte) error
}

type authority struct {
	cert    *x509.Certificate
	certPEM []byte
	key     crypto.Signer
}

type caHolder struct {
	mu    sync.Mutex
	store CAStore
	auth  *authority
}

// get returns the CA, creating and saving it on first use.
func (h *caHolder) get(ctx context.Context) (*authority, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.auth != nil {
		return h.auth, nil
	}
	if h.store == nil {
		return nil, errors.New("no certificate authority store configured")
	}
	certPEM, keyPEM, err := h.store.Load(ctx)
	if err != nil {
		return nil, fmt.Errorf("load certificate authority: %w", err)
	}
	if certPEM == nil {
		certPEM, keyPEM, err = newCA()
		if err != nil {
			return nil, err
		}
		if err := h.store.Save(ctx, certPEM, keyPEM); err != nil {
			return nil, fmt.Errorf("save certificate authority: %w", err)
		}
	}
	a, err := parseCA(certPEM, keyPEM)
	if err != nil {
		return nil, err
	}
	h.auth = a
	return a, nil
}

func newCA() (certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("generate CA key: %w", err)
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, nil, err
	}
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "IT Platform local CA", Organization: []string{"IT Platform"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(caValidity),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, nil, fmt.Errorf("create CA certificate: %w", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, fmt.Errorf("encode CA key: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), nil
}

func parseCA(certPEM, keyPEM []byte) (*authority, error) {
	cb, _ := pem.Decode(certPEM)
	if cb == nil {
		return nil, errors.New("stored CA certificate is not valid PEM")
	}
	cert, err := x509.ParseCertificate(cb.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse CA certificate: %w", err)
	}
	kb, _ := pem.Decode(keyPEM)
	if kb == nil {
		return nil, errors.New("stored CA key is not valid PEM")
	}
	key, err := x509.ParseECPrivateKey(kb.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse CA key: %w", err)
	}
	return &authority{cert: cert, certPEM: certPEM, key: key}, nil
}

func randomSerial() (*big.Int, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, fmt.Errorf("generate serial: %w", err)
	}
	return serial, nil
}

// CACertPEM returns the CA certificate (public — safe to hand to anyone) for
// installing on devices, creating the CA first if needed.
func (m *Manager) CACertPEM(ctx context.Context) ([]byte, error) {
	a, err := m.ca.get(ctx)
	if err != nil {
		return nil, err
	}
	return a.certPEM, nil
}

// tlsDir holds the issued certificate + key per module route (and the main
// site, under "_main"). Lives under confDir — the host directory bind-mounted
// into both this container and the nginx one — so nginx can read the files.
func (m *Manager) tlsDir(moduleID string) string {
	return filepath.Join(m.confDir, "tls", moduleID)
}

// CertProvider is where the platform's HTTPS certificates come from. The
// proxy asks it, for every vhost it writes, to make sure two files hold a
// currently valid certificate and key for a hostname; the nginx side is the
// same whatever the source:
//
//   - the local certificate authority (below; the default),
//   - a certificate the admin uploaded (one file set, used for every name it
//     covers),
//   - Let's Encrypt, by DNS challenge or by an open port.
//
// It must be safe to call often and from several goroutines: it returns at
// once when the files are already good, and only does work (issue, renew,
// copy) when they aren't.
type CertProvider interface {
	EnsureCert(ctx context.Context, certPath, keyPath, hostname string) error
}

// SetCertProvider chooses where certificates come from. Call
// ApplyMainSite/SetRoutes again afterwards to rewrite what is already there.
func (m *Manager) SetCertProvider(p CertProvider) {
	m.providerMu.Lock()
	m.provider = p
	m.providerMu.Unlock()
}

func (m *Manager) certProvider() CertProvider {
	m.providerMu.RLock()
	defer m.providerMu.RUnlock()
	if m.provider == nil {
		return localCerts{m}
	}
	return m.provider
}

// ensureCert returns the paths (as this container sees them) of a certificate
// + key for hostname, from the chosen provider. name is the route name ("" for
// a module's primary route) and keeps one module's routes apart.
func (m *Manager) ensureCert(ctx context.Context, moduleID, name, hostname string) (certPath, keyPath string, err error) {
	if name == "" {
		name = "default"
	}
	dir := m.tlsDir(moduleID)
	certPath = filepath.Join(dir, name+".crt")
	keyPath = filepath.Join(dir, name+".key")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", fmt.Errorf("create tls dir: %w", err)
	}
	if err := m.certProvider().EnsureCert(ctx, certPath, keyPath, hostname); err != nil {
		return "", "", err
	}
	return certPath, keyPath, nil
}

// localCerts issues certificates from the platform's own authority.
type localCerts struct{ m *Manager }

func (l localCerts) EnsureCert(ctx context.Context, certPath, keyPath, hostname string) error {
	ca, err := l.m.ca.get(ctx)
	if err != nil {
		return err
	}
	if certIsCurrent(certPath, keyPath, hostname, ca.cert) {
		return nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return fmt.Errorf("generate tls key: %w", err)
	}
	serial, err := randomSerial()
	if err != nil {
		return err
	}
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: hostname},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(leafValidity),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if ip := net.ParseIP(hostname); ip != nil {
		template.IPAddresses = []net.IP{ip}
	} else {
		template.DNSNames = []string{hostname}
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		return fmt.Errorf("create tls cert: %w", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return fmt.Errorf("encode tls key: %w", err)
	}
	// Server certificate first, then the CA, so a client can build the chain.
	certPEM := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), ca.certPEM...)
	return writeCertFiles(certPath, keyPath, certPEM, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}))
}

// writeCertFiles writes a certificate and its key, but only when they differ
// from what is there, so a daily "make sure" doesn't touch files (and nginx
// has no reason to care) unless something changed.
func writeCertFiles(certPath, keyPath string, certPEM, keyPEM []byte) error {
	if old, err := os.ReadFile(certPath); err == nil && string(old) == string(certPEM) {
		if oldKey, err := os.ReadFile(keyPath); err == nil && string(oldKey) == string(keyPEM) {
			return nil
		}
	}
	if err := os.WriteFile(certPath, certPEM, 0o644); err != nil {
		return fmt.Errorf("write tls cert: %w", err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		return fmt.Errorf("write tls key: %w", err)
	}
	return nil
}

// certIsCurrent reports whether the files hold a usable certificate for
// exactly hostname, issued by ca and not about to expire.
func certIsCurrent(certPath, keyPath, hostname string, ca *x509.Certificate) bool {
	pair, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil || len(pair.Certificate) == 0 {
		return false
	}
	cert, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return false
	}
	return cert.VerifyHostname(hostname) == nil &&
		cert.CheckSignatureFrom(ca) == nil &&
		time.Now().Add(leafRenewBefore).Before(cert.NotAfter)
}

// CertExpiry describes the certificate in use that runs out first: when, and
// how long it was valid for in all (so a caller can judge "soon" relative to
// its lifetime). ok is false when none is in use (HTTP mode, or none issued).
func (m *Manager) CertExpiry() (notAfter time.Time, lifetime time.Duration, ok bool) {
	files, _ := filepath.Glob(filepath.Join(m.confDir, "tls", "*", "*.crt"))
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		block, _ := pem.Decode(data)
		if block == nil {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			continue
		}
		if !ok || cert.NotAfter.Before(notAfter) {
			notAfter, lifetime, ok = cert.NotAfter, cert.NotAfter.Sub(cert.NotBefore), true
		}
	}
	return notAfter, lifetime, ok
}
