package proxy

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"os"
	"strings"
	"testing"
)

type memStore struct{ cert, key []byte }

func (s *memStore) Load(context.Context) ([]byte, []byte, error) { return s.cert, s.key, nil }
func (s *memStore) Save(_ context.Context, c, k []byte) error    { s.cert, s.key = c, k; return nil }

type noReload struct{}

func (noReload) ReloadNginx(context.Context, string) error { return nil }

func TestIssuedCertChainsToCA(t *testing.T) {
	store := &memStore{}
	m := NewManager(noReload{}, t.TempDir(), "nginx")
	m.SetCAStore(store)
	ctx := context.Background()

	certPath, keyPath, err := m.ensureCert(ctx, "wiki", "", "wiki.it.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if store.cert == nil {
		t.Fatal("CA was not saved")
	}
	data, _ := os.ReadFile(certPath)
	block, _ := pem.Decode(data)
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(store.cert)
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: "wiki.it.example.com"}); err != nil {
		t.Fatalf("leaf doesn't verify against the CA: %v", err)
	}

	// Asking again reuses the files; another hostname re-issues.
	before, _ := os.ReadFile(certPath)
	if _, _, err := m.ensureCert(ctx, "wiki", "", "wiki.it.example.com"); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(certPath); string(after) != string(before) {
		t.Error("certificate was re-issued although still valid")
	}
	if _, _, err := m.ensureCert(ctx, "wiki", "", "wiki.other.example.com"); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(certPath); string(after) == string(before) {
		t.Error("certificate wasn't re-issued for a new hostname")
	}
	_ = keyPath

	// A fresh manager over the same store keeps the same CA (restart/restore).
	m2 := NewManager(noReload{}, t.TempDir(), "nginx")
	m2.SetCAStore(store)
	got, err := m2.CACertPEM(ctx)
	if err != nil || string(got) != string(store.cert) {
		t.Fatalf("CA changed across managers: %v", err)
	}
}

func TestVhostFollowsHTTPSMode(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(noReload{}, dir, "nginx")
	m.SetCAStore(&memStore{})
	ctx := context.Background()
	route := []RouteTarget{{Hostname: "wiki.it.example.com", Upstream: "itp-wiki-web-1:80"}}

	if err := m.SetRoutes(ctx, "wiki", route); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(m.confPath("wiki", ""))
	if string(b) == "" || contains(string(b), "443") {
		t.Fatalf("HTTP mode should not listen on 443:\n%s", b)
	}

	m.SetHTTPS(true)
	if err := m.SetRoutes(ctx, "wiki", route); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(m.confPath("wiki", ""))
	if !contains(string(b), "listen 443 ssl") || !contains(string(b), "return 301 https://") || !contains(string(b), "/etc/nginx/conf.d/tls/wiki/default.crt") {
		t.Fatalf("HTTPS mode vhost is wrong:\n%s", b)
	}
	if _, err := os.Stat(dir + "/tls/wiki/default.crt"); err != nil {
		t.Errorf("certificate wasn't issued: %v", err)
	}
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }

func TestMainSiteFollowsDomainAndMode(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(noReload{}, dir, "nginx")
	m.SetCAStore(&memStore{})
	ctx := context.Background()

	if err := m.ApplyMainSite(ctx, "it.example.com"); err != nil {
		t.Fatal(err)
	}
	names, _ := os.ReadFile(dir + "/server/names.conf")
	if !contains(string(names), "server_name it.example.com;") {
		t.Fatalf("names.conf: %q", names)
	}
	if _, err := os.Stat(dir + "/server/tls.conf"); err == nil {
		t.Error("HTTP mode must not have an HTTPS snippet")
	}

	m.SetHTTPS(true)
	if err := m.ApplyMainSite(ctx, "other.example.com"); err != nil {
		t.Fatal(err)
	}
	tlsConf, _ := os.ReadFile(dir + "/server/tls.conf")
	if !contains(string(tlsConf), "listen 443 ssl;") || !contains(string(tlsConf), "http2 on;") || !contains(string(tlsConf), "/api/ca.crt") {
		t.Fatalf("tls.conf: %s", tlsConf)
	}
	names, _ = os.ReadFile(dir + "/server/names.conf")
	if !contains(string(names), "other.example.com") {
		t.Fatalf("names.conf didn't follow the domain: %q", names)
	}
	if _, _, ok := m.CertExpiry(); !ok {
		t.Error("an issued certificate should report an expiry")
	}

	m.SetHTTPS(false)
	if err := m.ApplyMainSite(ctx, "other.example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir + "/server/tls.conf"); err == nil {
		t.Error("switching to HTTP must remove the HTTPS snippet")
	}
	if _, err := os.Stat(dir + "/tls/_main"); err == nil {
		t.Error("switching to HTTP must remove the main site's certificate")
	}
}
