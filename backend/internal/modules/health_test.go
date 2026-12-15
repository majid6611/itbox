package modules

import (
	"strings"
	"testing"

	"it-platform/backend/internal/docker"
)

func TestHealthRequiresCompletedChecks(t *testing.T) {
	for _, tc := range []struct {
		health string
		ready  bool
	}{{"starting", false}, {"unhealthy", false}, {"healthy", true}, {"", true}} {
		ok, detail, err := containerHealth([]docker.ContainerState{
			{Name: "setup", State: "exited", OneShot: true},
			{Name: "server", State: "running", Health: tc.health},
		})
		if err != nil || ok != tc.ready || (!ok && !strings.Contains(detail, tc.health)) {
			t.Errorf("health %q: ready=%v detail=%q err=%v", tc.health, ok, detail, err)
		}
	}
}
