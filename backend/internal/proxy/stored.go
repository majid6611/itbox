package proxy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"time"
)

// CertStore keeps certificates that aren't derived on the spot (an uploaded
// one, or one obtained from Let's Encrypt). LoadCert returns nil slices and no
// error when there is none under that id.
type CertStore interface {
	LoadCert(ctx context.Context, id string) (certPEM, keyPEM []byte, err error)
}

// storedCerts serves one stored certificate for every vhost it covers.
type storedCerts struct {
	store CertStore
	id    string
}

// NewStoredCerts is the provider for a certificate kept under id in store.
func NewStoredCerts(store CertStore, id string) CertProvider { return storedCerts{store, id} }

func (s storedCerts) EnsureCert(ctx context.Context, certPath, keyPath, hostname string) error {
	certPEM, keyPEM, err := s.store.LoadCert(ctx, s.id)
	if err != nil {
		return fmt.Errorf("load certificate: %w", err)
	}
	if certPEM == nil {
		return errors.New("no certificate has been set up yet")
	}
	leaf, err := leafOf(certPEM)
	if err != nil {
		return err
	}
	if time.Now().After(leaf.NotAfter) {
		return fmt.Errorf("the certificate expired on %s", leaf.NotAfter.Format("2006-01-02"))
	}
	if err := leaf.VerifyHostname(hostname); err != nil {
		return fmt.Errorf("the certificate doesn't cover %s", hostname)
	}
	return writeCertFiles(certPath, keyPath, certPEM, keyPEM)
}

func leafOf(certPEM []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return nil, errors.New("the certificate is not valid PEM")
	}
	return x509.ParseCertificate(block.Bytes)
}

// CertInfo describes a certificate for showing to the admin.
type CertInfo struct {
	Names     []string  `json:"names"`
	Issuer    string    `json:"issuer"`
	NotBefore time.Time `json:"not_before"`
	NotAfter  time.Time `json:"not_after"`
}

// ValidateCertificate checks that certPEM (the certificate, optionally
// followed by its chain) and keyPEM belong together, are currently valid, and
// cover every name in need. It returns what the certificate is, or an error
// written for the admin who uploaded it.
func ValidateCertificate(certPEM, keyPEM []byte, need []string) (*CertInfo, error) {
	if _, err := tls.X509KeyPair(certPEM, keyPEM); err != nil {
		return nil, fmt.Errorf("the certificate and the private key don't belong together, or one of them isn't valid PEM (%v)", err)
	}
	leaf, err := leafOf(certPEM)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if now.After(leaf.NotAfter) {
		return nil, fmt.Errorf("the certificate expired on %s", leaf.NotAfter.Format("2006-01-02"))
	}
	if now.Before(leaf.NotBefore) {
		return nil, fmt.Errorf("the certificate isn't valid until %s", leaf.NotBefore.Format("2006-01-02"))
	}
	var missing []string
	for _, n := range need {
		if leaf.VerifyHostname(n) != nil {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		shown := missing
		if len(shown) > 4 {
			shown = append(append([]string{}, shown[:4]...), fmt.Sprintf("and %d more", len(missing)-4))
		}
		return nil, fmt.Errorf("the certificate doesn't cover %s — every service has its own address, so it needs a wildcard certificate (for example *.%s)", strings.Join(shown, ", "), wildcardHint(need))
	}
	names := append([]string{}, leaf.DNSNames...)
	for _, ip := range leaf.IPAddresses {
		names = append(names, ip.String())
	}
	return &CertInfo{Names: names, Issuer: leaf.Issuer.CommonName, NotBefore: leaf.NotBefore, NotAfter: leaf.NotAfter}, nil
}

// wildcardHint is the domain to suggest in the error: the first required name
// is the platform's own address.
func wildcardHint(need []string) string {
	if len(need) == 0 {
		return "your-domain"
	}
	return need[0]
}

// CertificateInfo describes the certificate stored under id, or nil if none.
func CertificateInfo(ctx context.Context, store CertStore, id string) (*CertInfo, error) {
	certPEM, _, err := store.LoadCert(ctx, id)
	if err != nil || certPEM == nil {
		return nil, err
	}
	leaf, err := leafOf(certPEM)
	if err != nil {
		return nil, err
	}
	names := append([]string{}, leaf.DNSNames...)
	for _, ip := range leaf.IPAddresses {
		names = append(names, ip.String())
	}
	return &CertInfo{Names: names, Issuer: leaf.Issuer.CommonName, NotBefore: leaf.NotBefore, NotAfter: leaf.NotAfter}, nil
}
