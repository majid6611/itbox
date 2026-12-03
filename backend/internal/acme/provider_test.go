package acme

import (
	"crypto/x509"
	"testing"
	"time"
)

func TestRenewalIsRelativeToTheCertificatesLifetime(t *testing.T) {
	cert := func(lifetime, left time.Duration) *x509.Certificate {
		end := time.Now().Add(left)
		return &x509.Certificate{NotBefore: end.Add(-lifetime), NotAfter: end}
	}
	day := 24 * time.Hour
	for _, c := range []struct {
		name     string
		lifetime time.Duration
		left     time.Duration
		due      bool
	}{
		{"90-day, 40 days left", 90 * day, 40 * day, false},
		{"90-day, 25 days left", 90 * day, 25 * day, true},
		{"45-day, 20 days left", 45 * day, 20 * day, false},
		{"45-day, 10 days left", 45 * day, 10 * day, true},
		{"6-day short-lived, 5 days left", 6 * day, 5 * day, false},
		{"6-day short-lived, 1 day left", 6 * day, 1 * day, true},
		{"expired", 90 * day, -time.Hour, true},
	} {
		if got := dueForRenewal(cert(c.lifetime, c.left)); got != c.due {
			t.Errorf("%s: due=%v, want %v", c.name, got, c.due)
		}
	}
}
