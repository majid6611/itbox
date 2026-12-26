package modules

import (
	"os"
	"slices"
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

// A full restore starts modules one by one: what a module needs comes first.
func TestRequiredModulesComeFirst(t *testing.T) {
	needs := map[string][]string{"meeting-transcripts": {"video-jitsi"}, "office": {"fileshare-webdav"}, "a": {"missing"}}
	got := requiredFirst([]string{"a", "meeting-transcripts", "office", "video-jitsi", "wiki"}, func(id string) []string { return needs[id] })
	want := []string{"a", "video-jitsi", "meeting-transcripts", "office", "wiki"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// An older platform doesn't fill in ADDON_…; the module must still be valid.
func TestVideoCallsWorkWithoutTheAddonValue(t *testing.T) {
	compose, err := os.ReadFile("../../../modules/video-jitsi/docker-compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(compose), "${ADDON_MEETING_TRANSCRIPTS}") {
		t.Fatal("every use needs a default: ${ADDON_MEETING_TRANSCRIPTS:-0}")
	}
}
