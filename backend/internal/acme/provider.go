package acme

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"

	"it-platform/backend/internal/syslog"
)

// A certificate is renewed when a third of its lifetime is left — a month for
// today's 90-day Let's Encrypt certificates, ~15 days for the 45-day ones
// planned, 2 days for a 6-day short-lived one — which leaves ample time to
// notice and fix a renewal that keeps failing.
func dueForRenewal(c *x509.Certificate) bool {
	lifetime := c.NotAfter.Sub(c.NotBefore)
	return time.Until(c.NotAfter) < lifetime/3
}

// Store is where the account, the certificate and the settings live.
type Store interface {
	LoadConfig(ctx context.Context) (Config, error)
	LoadAccountKey(ctx context.Context) ([]byte, error) // nil = none yet
	SaveAccountKey(ctx context.Context, key []byte) error
	LoadCert(ctx context.Context) (certPEM, keyPEM []byte, err error) // nil = none yet
	SaveCert(ctx context.Context, certPEM, keyPEM []byte) error
	// RecordResult notes how the last attempt went; "" means it worked.
	RecordResult(ctx context.Context, failure string)
}

// Provider is the proxy's certificate source for the Let's Encrypt modes: one
// certificate, kept in the store, covering every address that is served,
// obtained and renewed by Obtain.
type Provider struct {
	Store Store
	// Names are the addresses the certificate must cover right now.
	Names func(ctx context.Context) []string

	mu sync.Mutex
}

// EnsureCert makes the two files hold the stored certificate for hostname,
// getting or renewing it first when it is missing, lacks a name that is now
// served, or is close to expiring. A failed renewal is not fatal while the
// certificate we have is still valid: it keeps being served and the failure is
// recorded (the dashboard shows it).
func (p *Provider) EnsureCert(ctx context.Context, certPath, keyPath, hostname string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	certPEM, keyPEM, err := p.Store.LoadCert(ctx)
	if err != nil {
		return fmt.Errorf("load certificate: %w", err)
	}
	if !p.good(ctx, certPEM, hostname) {
		newCert, newKey, obtainErr := p.obtain(ctx, hostname)
		switch {
		case obtainErr == nil:
			certPEM, keyPEM = newCert, newKey
		case usable(certPEM, hostname):
			// Couldn't renew, but what we have still works for this address.
			syslog.Warn("platform", "Couldn't renew the Let's Encrypt certificate (the current one keeps being used): %v", obtainErr)
		default:
			return obtainErr
		}
	}
	if !usable(certPEM, hostname) {
		return fmt.Errorf("the certificate doesn't cover %s", hostname)
	}
	return writeFiles(certPath, keyPath, certPEM, keyPEM)
}

// Renew gets a new certificate now, whatever the current one's state; used
// when the admin sets the mode up, to find out at once whether it works.
func (p *Provider) Renew(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, _, err := p.obtain(ctx)
	return err
}

// names are the served addresses plus the ones being asked for right now: a
// module being installed isn't "running" yet, but its address needs a
// certificate before it can start.
func (p *Provider) names(ctx context.Context, extra ...string) []string {
	names := slices.Clone(p.Names(ctx))
	for _, e := range extra {
		if e != "" && !slices.Contains(names, e) {
			names = append(names, e)
		}
	}
	return names
}

// good reports whether the stored certificate covers every name that is
// served and isn't due for renewal.
func (p *Provider) good(ctx context.Context, certPEM []byte, hostname string) bool {
	leaf := leafOf(certPEM)
	if leaf == nil || dueForRenewal(leaf) {
		return false
	}
	for _, n := range p.names(ctx, hostname) {
		if leaf.VerifyHostname(n) != nil {
			return false
		}
	}
	return true
}

// obtain asks the ACME service for a certificate for every served name, saves
// it, and records the outcome. Callers hold p.mu.
func (p *Provider) obtain(ctx context.Context, extra ...string) (certPEM, keyPEM []byte, err error) {
	defer func() {
		if err != nil {
			p.Store.RecordResult(ctx, err.Error())
		} else {
			p.Store.RecordResult(ctx, "")
		}
	}()
	cfg, err := p.Store.LoadConfig(ctx)
	if err != nil {
		return nil, nil, err
	}
	account, err := p.Store.LoadAccountKey(ctx)
	if err != nil {
		return nil, nil, err
	}
	if account == nil {
		if account, err = NewAccountKey(); err != nil {
			return nil, nil, err
		}
		if err := p.Store.SaveAccountKey(ctx, account); err != nil {
			return nil, nil, err
		}
	}
	certPEM, keyPEM, err = Obtain(ctx, account, cfg, sortedCopy(p.names(ctx, extra...)))
	if err != nil {
		return nil, nil, err
	}
	if err := p.Store.SaveCert(ctx, certPEM, keyPEM); err != nil {
		return nil, nil, fmt.Errorf("save certificate: %w", err)
	}
	syslog.Info("platform", "Got a new Let's Encrypt certificate")
	return certPEM, keyPEM, nil
}

func leafOf(certPEM []byte) *x509.Certificate {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return nil
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil
	}
	return c
}

// usable: valid now and covers hostname.
func usable(certPEM []byte, hostname string) bool {
	leaf := leafOf(certPEM)
	return leaf != nil && time.Now().Before(leaf.NotAfter) && leaf.VerifyHostname(hostname) == nil
}

func writeFiles(certPath, keyPath string, certPEM, keyPEM []byte) error {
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
