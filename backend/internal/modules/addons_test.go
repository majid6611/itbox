package modules

import (
	"os"
	"strings"
	"testing"
)

func TestAddonEnv(t *testing.T) {
	got := addonEnv([]string{"meeting-transcripts", "other"}, func(id string) bool { return id == "meeting-transcripts" })
	if got["ADDON_MEETING_TRANSCRIPTS"] != "1" || got["ADDON_OTHER"] != "0" || len(got) != 2 {
		t.Fatalf("got %v", got)
	}
}

// Removing or stopping a module would pull its network from under an add-on.
func TestBlockingAddon(t *testing.T) {
	installed := func(id string) bool { return id == "b" }
	if got := blockingAddon([]string{"a", "b"}, installed); got != "b" {
		t.Fatalf("got %q", got)
	}
	if got := blockingAddon([]string{"a"}, installed); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestVideoCallsStayOnOurServer(t *testing.T) {
	compose, err := os.ReadFile("../../../modules/video-jitsi/docker-compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(compose), "STUN_HOST") || strings.Contains(string(compose), "google") {
		t.Fatal("video calls must not use an outside STUN server")
	}
	m, err := LoadManifest("../../../modules/video-jitsi")
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Addons) != 1 || m.Addons[0] != "meeting-transcripts" {
		t.Fatalf("addons = %v", m.Addons)
	}
}
