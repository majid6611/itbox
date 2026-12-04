package acme

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-acme/lego/v4/challenge"
	"github.com/go-acme/lego/v4/challenge/dns01"
)

// These tests talk to Pebble, Let's Encrypt's own test server, and its
// challenge test server — see scripts/test-acme.sh. They skip without it.
func pebble(t *testing.T) (directory, challsrv string) {
	t.Helper()
	directory, challsrv = os.Getenv("ACME_TEST_DIRECTORY"), os.Getenv("ACME_TEST_CHALLSRV")
	if directory == "" || challsrv == "" {
		t.Skip("ACME_TEST_DIRECTORY / ACME_TEST_CHALLSRV not set (run scripts/test-acme.sh)")
	}
	return directory, challsrv
}

func post(t *testing.T, url string, body any) {
	t.Helper()
	b, _ := json.Marshal(body)
	resp, err := http.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}

// names resolve to this machine, where the HTTP challenge is answered.
func pointAtUs(t *testing.T, challsrv string, names ...string) {
	for _, n := range names {
		post(t, challsrv+"/add-a", map[string]any{"host": n, "addresses": []string{"127.0.0.1"}})
	}
}

func leaf(t *testing.T, certPEM []byte) *x509.Certificate {
	t.Helper()
	b, _ := pem.Decode(certPEM)
	if b == nil {
		t.Fatal("no certificate in the answer")
	}
	c, err := x509.ParseCertificate(b.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestObtainByHTTPChallenge(t *testing.T) {
	directory, challsrv := pebble(t)
	names := []string{"it.test", "wiki.it.test", "api.s3.it.test"}
	pointAtUs(t, challsrv, names...)

	// Answer the challenge the way nginx would: serve the webroot on the port
	// Pebble connects to.
	root := t.TempDir()
	srv := &http.Server{Addr: ":5002", Handler: http.FileServer(http.Dir(root))}
	go srv.ListenAndServe()
	defer srv.Close()
	time.Sleep(200 * time.Millisecond)

	key, _ := NewAccountKey()
	certPEM, keyPEM, err := Obtain(context.Background(), key, Config{Email: "admin@it.test", Challenge: HTTP, DirectoryURL: directory, Webroot: root}, names)
	if err != nil {
		t.Fatal(err)
	}
	c := leaf(t, certPEM)
	for _, n := range names {
		if err := c.VerifyHostname(n); err != nil {
			t.Errorf("certificate doesn't cover %s: %v", n, err)
		}
	}
	if len(keyPEM) == 0 {
		t.Error("no private key returned")
	}
	// The token file is cleaned up afterwards.
	if left, _ := filepath.Glob(filepath.Join(root, ".well-known", "acme-challenge", "*")); len(left) != 0 {
		t.Errorf("challenge files left behind: %v", left)
	}
	// The same account key is reused, not re-registered (no error the second time).
	if _, _, err := Obtain(context.Background(), key, Config{Email: "admin@it.test", Challenge: HTTP, DirectoryURL: directory, Webroot: root}, names[:1]); err != nil {
		t.Fatalf("second request with the same account: %v", err)
	}
}

// challsrvDNS answers the DNS challenge by publishing the TXT record on the
// test DNS server — standing in for Cloudflare and the like.
type challsrvDNS struct {
	t        *testing.T
	challsrv string
}

func (c challsrvDNS) Present(domain, token, keyAuth string) error {
	info := dns01.GetChallengeInfo(domain, keyAuth)
	post(c.t, c.challsrv+"/set-txt", map[string]any{"host": info.EffectiveFQDN, "value": info.Value})
	return nil
}
func (c challsrvDNS) CleanUp(domain, token, keyAuth string) error {
	info := dns01.GetChallengeInfo(domain, keyAuth)
	post(c.t, c.challsrv+"/clear-txt", map[string]any{"host": info.EffectiveFQDN})
	return nil
}

func TestObtainWildcardByDNSChallenge(t *testing.T) {
	directory, challsrv := pebble(t)
	testDNS = func() (challenge.Provider, []dns01.ChallengeOption) {
		return challsrvDNS{t, challsrv}, []dns01.ChallengeOption{
			dns01.AddRecursiveNameservers([]string{"127.0.0.1:8053"}),
			dns01.DisableAuthoritativeNssPropagationRequirement(),
		}
	}
	defer func() { testDNS = nil }()

	key, _ := NewAccountKey()
	names := []string{"dns.test", "*.dns.test", "*.s3.dns.test"}
	certPEM, _, err := Obtain(context.Background(), key, Config{Email: "admin@dns.test", Challenge: DNS, DirectoryURL: directory}, names)
	if err != nil {
		t.Fatal(err)
	}
	c := leaf(t, certPEM)
	for _, n := range []string{"dns.test", "wiki.dns.test", "api.s3.dns.test"} {
		if err := c.VerifyHostname(n); err != nil {
			t.Errorf("wildcard certificate doesn't cover %s: %v", n, err)
		}
	}
}

func TestRefusedByTheCertificateService(t *testing.T) {
	directory, _ := pebble(t)
	// Nothing answers the challenge, so the service must refuse — and we must
	// say so rather than hang or return a certificate.
	root := t.TempDir()
	key, _ := NewAccountKey()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	_, _, err := Obtain(ctx, key, Config{Email: "a@b.test", Challenge: HTTP, DirectoryURL: directory, Webroot: root}, []string{"nobody-home.test"})
	if err == nil {
		t.Fatal("a certificate was issued although the challenge could not be answered")
	}
}

func TestDNSProviderNeedsItsCredentials(t *testing.T) {
	if _, err := newDNSProvider("cloudflare", map[string]string{}); err == nil || !strings.Contains(err.Error(), "required") {
		t.Errorf("missing token: %v", err)
	}
	if _, err := newDNSProvider("nope", nil); err == nil {
		t.Error("unknown provider accepted")
	}
	// Each supported provider builds from just its listed credentials (no
	// network is touched), and an unlisted key is never put in the environment.
	for _, info := range Providers() {
		creds := map[string]string{"LEGO_CA_CERTIFICATES": "/etc/passwd"}
		for _, f := range info.Fields {
			creds[f.Key] = "x"
		}
		if _, err := newDNSProvider(info.ID, creds); err != nil {
			t.Errorf("%s: %v", info.ID, err)
		}
		if os.Getenv("LEGO_CA_CERTIFICATES") == "/etc/passwd" {
			t.Fatalf("%s: an unlisted credential reached the environment", info.ID)
		}
		for _, f := range info.Fields {
			if os.Getenv(f.Key) != "" {
				t.Errorf("%s: %s left in the environment", info.ID, f.Key)
			}
		}
	}
}

// memStore is a Store in memory that counts how often a certificate is asked for.
type memStore struct {
	mu                 sync.Mutex
	cfg                Config
	account, cert, key []byte
	lastFailure        string
	results            int
}

func (m *memStore) LoadConfig(context.Context) (Config, error)     { return m.cfg, nil }
func (m *memStore) LoadAccountKey(context.Context) ([]byte, error) { return m.account, nil }
func (m *memStore) SaveAccountKey(_ context.Context, k []byte) error {
	m.account = k
	return nil
}
func (m *memStore) LoadCert(context.Context) ([]byte, []byte, error) { return m.cert, m.key, nil }
func (m *memStore) SaveCert(_ context.Context, c, k []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cert, m.key = c, k
	return nil
}
func (m *memStore) RecordResult(_ context.Context, failure string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastFailure = failure
	m.results++
}

func TestProviderObtainsOnceAndRenewsWhenNamesGrow(t *testing.T) {
	directory, challsrv := pebble(t)
	pointAtUs(t, challsrv, "it.prov.test", "wiki.it.prov.test", "chat.it.prov.test")
	root := t.TempDir()
	srv := &http.Server{Addr: ":5002", Handler: http.FileServer(http.Dir(root))}
	go srv.ListenAndServe()
	defer srv.Close()
	time.Sleep(200 * time.Millisecond)

	store := &memStore{cfg: Config{Email: "a@prov.test", Challenge: HTTP, DirectoryURL: directory, Webroot: root}}
	names := []string{"it.prov.test", "wiki.it.prov.test"}
	p := &Provider{Store: store, Names: func(context.Context) []string { return names }}
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "c.crt"), filepath.Join(dir, "c.key")
	ctx := context.Background()

	if err := p.EnsureCert(ctx, cert, key, "wiki.it.prov.test"); err != nil {
		t.Fatal(err)
	}
	if store.results != 1 || store.lastFailure != "" {
		t.Fatalf("first call should obtain once and succeed: results=%d failure=%q", store.results, store.lastFailure)
	}
	if err := p.EnsureCert(ctx, cert, key, "it.prov.test"); err != nil {
		t.Fatal(err)
	}
	if store.results != 1 {
		t.Errorf("a second address under the same certificate must not ask again (asked %d times)", store.results)
	}

	// A module is installed: a name the certificate lacks is now served.
	names = append(names, "chat.it.prov.test")
	if err := p.EnsureCert(ctx, cert, key, "chat.it.prov.test"); err != nil {
		t.Fatal(err)
	}
	if store.results != 2 {
		t.Errorf("a new name should trigger one new certificate (asked %d times)", store.results)
	}

	// A module being installed isn't served yet, so it isn't in names — but
	// its address is being asked for, and must get covered.
	if err := p.EnsureCert(ctx, cert, key, "new.it.prov.test"); err != nil {
		t.Fatalf("an address asked for but not yet listed must be added to the certificate: %v", err)
	}
	if store.results != 3 {
		t.Errorf("that should trigger one new certificate (asked %d times)", store.results)
	}
	names = append(names, "new.it.prov.test")

	// The service becomes unreachable: what we have is still served for the
	// names it covers, the failure is recorded, and nothing errors.
	store.cfg.DirectoryURL = "https://localhost:1/dir"
	names = append(names, "later.it.prov.test")
	if err := p.EnsureCert(ctx, cert, key, "wiki.it.prov.test"); err != nil {
		t.Fatalf("a failed renewal must not break an address the current certificate covers: %v", err)
	}
	if store.lastFailure == "" {
		t.Error("the failed renewal wasn't recorded")
	}
	if err := p.EnsureCert(ctx, cert, key, "later.it.prov.test"); err == nil {
		t.Error("an address the certificate doesn't cover, with renewal failing, must be an error")
	}
}
