package proxy

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"
)

// selfMade builds a certificate + key PEM pair for names, valid for the given
// span, the way an admin's wildcard certificate would arrive.
func selfMade(t *testing.T, names []string, notBefore, notAfter time.Time) (certPEM, keyPEM []byte) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{
		SerialNumber: newSerial(t),
		Subject:      pkix.Name{CommonName: names[0]},
		NotBefore:    notBefore, NotAfter: notAfter,
		DNSNames: names, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalECPrivateKey(key)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
}

func newSerial(t *testing.T) *big.Int {
	t.Helper()
	n, err := randomSerial()
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestValidateCertificate(t *testing.T) {
	now := time.Now()
	need := []string{"it.example.com", "wiki.it.example.com", "api.s3.it.example.com"}

	good, key := selfMade(t, []string{"it.example.com", "*.it.example.com", "*.s3.it.example.com"}, now.Add(-time.Hour), now.Add(24*time.Hour))
	if info, err := ValidateCertificate(good, key, need); err != nil || info.NotAfter.IsZero() {
		t.Fatalf("a good wildcard certificate was refused: %v", err)
	}

	// Wrong key for the certificate.
	_, otherKey := selfMade(t, []string{"x.example.com"}, now.Add(-time.Hour), now.Add(time.Hour))
	if _, err := ValidateCertificate(good, otherKey, need); err == nil || !strings.Contains(err.Error(), "belong together") {
		t.Errorf("mismatched key: %v", err)
	}
	// Doesn't cover the services (no wildcard).
	narrow, narrowKey := selfMade(t, []string{"it.example.com"}, now.Add(-time.Hour), now.Add(time.Hour))
	if _, err := ValidateCertificate(narrow, narrowKey, need); err == nil || !strings.Contains(err.Error(), "wildcard") || !strings.Contains(err.Error(), "wiki.it.example.com") {
		t.Errorf("uncovered names should say what is missing: %v", err)
	}
	// Expired.
	old, oldKey := selfMade(t, []string{"it.example.com", "*.it.example.com", "*.s3.it.example.com"}, now.Add(-48*time.Hour), now.Add(-time.Hour))
	if _, err := ValidateCertificate(old, oldKey, need); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Errorf("expired: %v", err)
	}
	// Garbage.
	if _, err := ValidateCertificate([]byte("nope"), []byte("nope"), need); err == nil {
		t.Error("garbage accepted")
	}
}

type fixedStore struct{ cert, key []byte }

func (f fixedStore) LoadCert(context.Context, string) ([]byte, []byte, error) {
	return f.cert, f.key, nil
}

func TestStoredCertServesOnlyWhatItCovers(t *testing.T) {
	now := time.Now()
	cert, key := selfMade(t, []string{"it.example.com", "*.it.example.com"}, now.Add(-time.Hour), now.Add(24*time.Hour))
	m := NewManager(noReload{}, t.TempDir(), "nginx")
	m.SetCertProvider(NewStoredCerts(fixedStore{cert, key}, "upload"))
	ctx := context.Background()

	certPath, keyPath, err := m.ensureCert(ctx, "wiki", "", "wiki.it.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(certPath); string(got) != string(cert) {
		t.Error("the uploaded certificate wasn't written for the vhost")
	}
	if got, _ := os.ReadFile(keyPath); string(got) != string(key) {
		t.Error("the uploaded key wasn't written for the vhost")
	}
	if _, _, err := m.ensureCert(ctx, "x", "", "wiki.other.com"); err == nil || !strings.Contains(err.Error(), "doesn't cover") {
		t.Errorf("an address outside the certificate must be refused: %v", err)
	}
	empty := NewManager(noReload{}, t.TempDir(), "nginx")
	empty.SetCertProvider(NewStoredCerts(fixedStore{}, "upload"))
	if _, _, err := empty.ensureCert(ctx, "wiki", "", "wiki.it.example.com"); err == nil {
		t.Error("no stored certificate should be an error")
	}
}
