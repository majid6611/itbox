// Package acme obtains HTTPS certificates from Let's Encrypt (or any ACME
// service) for the platform, by one of two challenges:
//
//   - "dns": the server proves it controls the domain by creating a DNS
//     record through the DNS provider's API. Nothing has to be reachable from
//     the internet, and one wildcard certificate covers every service — the
//     mode for a server whose ports can't be opened.
//   - "http": the ACME service connects to the server on port 80 and fetches
//     a token. The server must be reachable from the internet; there are no
//     wildcards, so the certificate names every address explicitly.
package acme

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/go-acme/lego/v4/certcrypto"
	"github.com/go-acme/lego/v4/certificate"
	"github.com/go-acme/lego/v4/challenge"
	"github.com/go-acme/lego/v4/challenge/dns01"
	"github.com/go-acme/lego/v4/lego"
	"github.com/go-acme/lego/v4/providers/dns/cloudflare"
	"github.com/go-acme/lego/v4/providers/dns/digitalocean"
	"github.com/go-acme/lego/v4/providers/dns/duckdns"
	"github.com/go-acme/lego/v4/providers/dns/route53"
	"github.com/go-acme/lego/v4/registration"
)

const (
	DNS  = "dns"
	HTTP = "http"
)

// Config is everything needed to ask for a certificate.
type Config struct {
	Email     string
	Challenge string // DNS or HTTP

	// For the DNS challenge: which provider, and its credentials (keys must be
	// among that provider's Fields).
	DNSProvider    string
	DNSCredentials map[string]string

	// DirectoryURL is the ACME service. Empty = Let's Encrypt's production
	// service. (Only tests, or a customer's own ACME service, set it.)
	DirectoryURL string
	// Webroot is the directory the HTTP challenge's tokens are written into;
	// the web server serves its /.well-known/acme-challenge/ over port 80.
	Webroot string
}

// Field is one credential a DNS provider needs.
type Field struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Optional bool   `json:"optional,omitempty"`
}

// ProviderInfo is a DNS provider the platform can use.
type ProviderInfo struct {
	ID     string  `json:"id"`
	Label  string  `json:"label"`
	Fields []Field `json:"fields"`
	create func() (challenge.Provider, error)
}

var providers = []ProviderInfo{
	{ID: "cloudflare", Label: "Cloudflare", Fields: []Field{{Key: "CLOUDFLARE_DNS_API_TOKEN", Label: "API token (permission: Zone → DNS → Edit)"}},
		create: func() (challenge.Provider, error) { return cloudflare.NewDNSProvider() }},
	{ID: "route53", Label: "Amazon Route 53", Fields: []Field{
		{Key: "AWS_ACCESS_KEY_ID", Label: "Access key ID"}, {Key: "AWS_SECRET_ACCESS_KEY", Label: "Secret access key"},
		{Key: "AWS_REGION", Label: "Region (for example us-east-1)"}, {Key: "AWS_HOSTED_ZONE_ID", Label: "Hosted zone ID", Optional: true}},
		create: func() (challenge.Provider, error) { return route53.NewDNSProvider() }},
	{ID: "digitalocean", Label: "DigitalOcean", Fields: []Field{{Key: "DO_AUTH_TOKEN", Label: "API token (read and write)"}},
		create: func() (challenge.Provider, error) { return digitalocean.NewDNSProvider() }},
	{ID: "duckdns", Label: "DuckDNS", Fields: []Field{{Key: "DUCKDNS_TOKEN", Label: "Account token"}},
		create: func() (challenge.Provider, error) { return duckdns.NewDNSProvider() }},
}

// Providers lists the supported DNS providers, for the settings screen.
func Providers() []ProviderInfo {
	out := make([]ProviderInfo, len(providers))
	copy(out, providers)
	return out
}

// ProviderByID looks a DNS provider up by its id.
func ProviderByID(id string) (*ProviderInfo, bool) { return providerByID(id) }

func providerByID(id string) (*ProviderInfo, bool) {
	for i := range providers {
		if providers[i].ID == id {
			return &providers[i], true
		}
	}
	return nil, false
}

// testDNS lets tests answer the DNS challenge without a real DNS provider.
// Never set outside tests.
var testDNS func() (challenge.Provider, []dns01.ChallengeOption)

// envMu serialises building a DNS provider: the library reads credentials
// from the process environment, so they are set just for that moment.
var envMu sync.Mutex

func newDNSProvider(id string, creds map[string]string) (challenge.Provider, error) {
	info, ok := providerByID(id)
	if !ok {
		return nil, fmt.Errorf("unknown DNS provider %q", id)
	}
	envMu.Lock()
	defer envMu.Unlock()
	var set []string
	defer func() {
		for _, k := range set {
			os.Unsetenv(k)
		}
	}()
	for _, f := range info.Fields {
		v := strings.TrimSpace(creds[f.Key])
		if v == "" {
			if f.Optional {
				continue
			}
			return nil, fmt.Errorf("%s: %q is required", info.Label, f.Label)
		}
		os.Setenv(f.Key, v)
		set = append(set, f.Key)
	}
	return info.create()
}

type user struct {
	email string
	reg   *registration.Resource
	key   crypto.PrivateKey
}

func (u *user) GetEmail() string                        { return u.email }
func (u *user) GetRegistration() *registration.Resource { return u.reg }
func (u *user) GetPrivateKey() crypto.PrivateKey        { return u.key }

// NewAccountKey makes a key for registering with the ACME service.
func NewAccountKey() ([]byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), nil
}

// Obtain asks the ACME service for one certificate covering names, proving
// control by cfg's challenge. accountKey is the registered account's key (a
// new account is registered under it on first use). It returns the
// certificate with its chain, and the certificate's private key, as PEM.
func Obtain(ctx context.Context, accountKey []byte, cfg Config, names []string) (certPEM, keyPEM []byte, err error) {
	if len(names) == 0 {
		return nil, nil, errors.New("no names to get a certificate for")
	}
	block, _ := pem.Decode(accountKey)
	if block == nil {
		return nil, nil, errors.New("the ACME account key is not valid")
	}
	priv, err := x509.ParseECPrivateKey(block.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("the ACME account key is not valid: %w", err)
	}

	var solver challenge.Provider
	var dnsOpts []dns01.ChallengeOption
	switch cfg.Challenge {
	case DNS:
		if testDNS != nil {
			solver, dnsOpts = testDNS()
		} else if solver, err = newDNSProvider(cfg.DNSProvider, cfg.DNSCredentials); err != nil {
			return nil, nil, err
		}
	case HTTP:
		if cfg.Webroot == "" {
			return nil, nil, errors.New("no webroot for the HTTP challenge")
		}
		solver = webrootProvider{cfg.Webroot}
	default:
		return nil, nil, fmt.Errorf("unknown challenge %q", cfg.Challenge)
	}

	u := &user{email: cfg.Email, key: priv}
	lc := lego.NewConfig(u)
	if cfg.DirectoryURL != "" {
		lc.CADirURL = cfg.DirectoryURL
	}
	lc.Certificate.KeyType = certcrypto.EC256
	client, err := lego.NewClient(lc)
	if err != nil {
		return nil, nil, fmt.Errorf("couldn't reach the certificate service: %w", err)
	}
	if cfg.Challenge == DNS {
		client.Challenge.Remove(challenge.HTTP01)
		client.Challenge.Remove(challenge.TLSALPN01)
		err = client.Challenge.SetDNS01Provider(solver, dnsOpts...)
	} else {
		client.Challenge.Remove(challenge.TLSALPN01)
		client.Challenge.Remove(challenge.DNS01)
		err = client.Challenge.SetHTTP01Provider(solver)
	}
	if err != nil {
		return nil, nil, err
	}

	// The account may already exist for this key; register only if it doesn't.
	reg, err := client.Registration.ResolveAccountByKey()
	if err != nil {
		reg, err = client.Registration.Register(registration.RegisterOptions{TermsOfServiceAgreed: true})
		if err != nil {
			return nil, nil, fmt.Errorf("couldn't register with the certificate service: %w", err)
		}
	}
	u.reg = reg

	type result struct {
		res *certificate.Resource
		err error
	}
	done := make(chan result, 1)
	go func() {
		res, err := client.Certificate.Obtain(certificate.ObtainRequest{Domains: names, Bundle: true})
		done <- result{res, err}
	}()
	select {
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	case r := <-done:
		if r.err != nil {
			return nil, nil, fmt.Errorf("the certificate service refused: %w", r.err)
		}
		return r.res.Certificate, r.res.PrivateKey, nil
	}
}

// webrootProvider answers the HTTP challenge by writing the token to a file
// the web server serves at /.well-known/acme-challenge/<token>.
type webrootProvider struct{ root string }

func (w webrootProvider) dir() string { return filepath.Join(w.root, ".well-known", "acme-challenge") }

func (w webrootProvider) Present(domain, token, keyAuth string) error {
	if err := os.MkdirAll(w.dir(), 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(w.dir(), filepath.Base(token)), []byte(keyAuth), 0o644)
}

func (w webrootProvider) CleanUp(domain, token, keyAuth string) error {
	return os.Remove(filepath.Join(w.dir(), filepath.Base(token)))
}

// sortedCopy is names, de-duplicated and ordered (so the same set always asks
// for the same certificate).
func sortedCopy(names []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range names {
		if n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}
