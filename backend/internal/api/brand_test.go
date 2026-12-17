package api

import (
	"strings"
	"testing"
)

func TestCleanBrandName(t *testing.T) {
	cases := []struct {
		in, want string
		ok       bool
	}{
		{"Acme Corp", "Acme Corp", true},
		{"  Acme  ", "Acme", true},
		{"", "", true},
		{"   ", "", true},
		{"Café Müller & Söhne", "Café Müller & Söhne", true},
		{"a\nb", "", false},
		{"a\x00b", "", false},
		{strings.Repeat("ä", 61), "", false},
	}
	for _, c := range cases {
		got, err := cleanBrandName(c.in)
		if (err == nil) != c.ok || got != c.want {
			t.Errorf("cleanBrandName(%q) = %q, %v", c.in, got, err)
		}
	}
	if got, _ := cleanBrandName(strings.Repeat("ä", 60)); got == "" {
		t.Error("60 characters should be allowed")
	}
}
