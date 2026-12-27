package modules

import "testing"

func TestWhichModulesAreBehindTheirFiles(t *testing.T) {
	manifest := &Manifest{Version: "1.0.10"}
	for _, c := range []struct {
		status, was string
		want        bool
	}{
		{"running", "1.0.9", true},
		{"stopped", "1.0.0", true},
		{"running", "1.0.10", false},
		{"running", "1.1.0", false}, // never downgrade
		{"error", "1.0.0", false},
		{"running", "", false},
	} {
		got := behind(Status{Status: c.status, Config: map[string]string{"MODULE_VERSION": c.was}}, manifest)
		if got != c.want {
			t.Errorf("%s %q: %v", c.status, c.was, got)
		}
	}
}
