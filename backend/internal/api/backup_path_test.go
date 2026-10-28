package api

import "testing"

func TestCleanBackupPath(t *testing.T) {
	good := map[string]string{"": "", "/": "", "shared/docs": "shared/docs", "/alice/report.pdf/": "alice/report.pdf", " a b/c ": "a b/c"}
	for in, want := range good {
		got, err := cleanBackupPath(in)
		if err != nil || got != want {
			t.Errorf("cleanBackupPath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"../etc", "a/../b", "a//b", "./a", "other:bucket", "a/\x00b"} {
		if _, err := cleanBackupPath(bad); err == nil {
			t.Errorf("cleanBackupPath(%q) should be refused", bad)
		}
	}
}
