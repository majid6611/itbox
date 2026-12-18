package api

import (
	"strings"
	"testing"
	"time"
)

func TestInviteNotice(t *testing.T) {
	cet := time.FixedZone("CET", 3600)
	s := time.Date(2026, 12, 20, 10, 0, 0, 0, cet)
	got := inviteNotice("Lunch", s, s.Add(time.Hour), false, false)
	for _, want := range []string{"“Lunch”", "Sun 20 Dec 2026, 10:00–11:00 CET"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q lacks %q", got, want)
		}
	}
	if g := inviteNotice("Off-site", s, s.AddDate(0, 0, 1), true, true); !strings.Contains(g, "(all day), repeating") {
		t.Errorf("all day / repeating: %q", g)
	}
	long := inviteNotice(strings.Repeat("x", 5000), s, s.Add(time.Hour), false, false)
	if len([]rune(long)) > 250 {
		t.Errorf("a very long title must not make a very long message, got %d characters", len([]rune(long)))
	}
}
