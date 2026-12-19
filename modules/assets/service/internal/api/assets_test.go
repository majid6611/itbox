package api

import (
	"testing"
	"time"
)

func TestWarrantyState(t *testing.T) {
	today := time.Date(2026, 12, 18, 15, 30, 0, 0, time.UTC)
	for _, tc := range []struct{ ends, want string }{
		{"", ""},
		{"nonsense", ""},
		{"2026-12-17", "expired"},
		{"2026-12-18", "soon"}, // ends today: still covered, but about to end
		{"2027-02-16", "soon"}, // 60 days ahead
		{"2027-02-17", "ok"},
		{"2030-01-01", "ok"},
	} {
		if got := warrantyState(tc.ends, today); got != tc.want {
			t.Errorf("ends %q: got %q, want %q", tc.ends, got, tc.want)
		}
	}
}

func TestCleanRejectsWhatTheListCannotHold(t *testing.T) {
	if _, err := clean(AssetBody{Name: "  "}); err == nil {
		t.Error("an empty name was accepted")
	}
	if _, err := clean(AssetBody{Name: "x", Kind: "toaster"}); err == nil {
		t.Error("an unknown kind was accepted")
	}
	if _, err := clean(AssetBody{Name: "x", WarrantyEnds: "31/12/2026"}); err == nil {
		t.Error("a badly written date was accepted")
	}
	b, err := clean(AssetBody{Name: " Laptop\n 7 ", Serial: "AB 12\r\n"})
	if err != nil || b.Name != "Laptop  7" || b.Kind != "other" || b.Serial != "AB 12" {
		t.Errorf("got %+v, %v", b, err)
	}
}
