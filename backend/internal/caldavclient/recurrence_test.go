package caldavclient

import (
	"testing"
	"time"

	"github.com/emersion/go-ical"
)

func rule(v string) []ical.Prop {
	return []ical.Prop{{Name: ical.PropRecurrenceRule, Value: v}}
}

func day(s string) time.Time {
	t, err := time.Parse("2006-01-02 15:04", s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestRepeatName(t *testing.T) {
	for in, want := range map[string]string{
		"FREQ=DAILY": "daily", "FREQ=WEEKLY": "weekly", "freq=monthly": "monthly",
		"FREQ=WEEKLY;BYDAY=MO,WE": "custom", "FREQ=DAILY;COUNT=5": "custom", "FREQ=WEEKLY;INTERVAL=2": "custom",
	} {
		if got := repeatName(in); got != want {
			t.Errorf("repeatName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWeeklyEventHappensOnEveryWeekInTheWindow(t *testing.T) {
	start := day("2026-12-03 15:00") // a Thursday
	got := occurrences(start, time.Hour, rule("FREQ=WEEKLY"), day("2026-12-01 00:00"), day("2026-12-31 00:00"), nil)
	want := []string{"2026-12-03 15:00", "2026-12-10 15:00", "2026-12-17 15:00", "2026-12-24 15:00"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i, w := range want {
		if !got[i].Equal(day(w)) {
			t.Errorf("occurrence %d = %v, want %s", i, got[i], w)
		}
	}
}

func TestSeriesStartedLongAgoStillShowsNow(t *testing.T) {
	got := occurrences(day("2025-01-06 09:00"), time.Hour, rule("FREQ=DAILY"), day("2026-12-05 00:00"), day("2026-12-06 00:00"), nil)
	if len(got) != 1 || !got[0].Equal(day("2026-12-05 09:00")) {
		t.Errorf("got %v", got)
	}
}

func TestNothingBeforeTheSeriesStarts(t *testing.T) {
	if got := occurrences(day("2027-01-05 09:00"), time.Hour, rule("FREQ=WEEKLY"), day("2026-12-01 00:00"), day("2026-12-31 00:00"), nil); len(got) != 0 {
		t.Errorf("got %v", got)
	}
}

func TestADateTakenOutOfTheSeriesIsSkipped(t *testing.T) {
	props := append(rule("FREQ=DAILY"), ical.Prop{Name: ical.PropExceptionDates, Value: "20261204T150000Z"})
	got := occurrences(day("2026-12-03 15:00"), time.Hour, props, day("2026-12-03 00:00"), day("2026-12-06 00:00"), nil)
	if len(got) != 2 || !got[0].Equal(day("2026-12-03 15:00")) || !got[1].Equal(day("2026-12-05 15:00")) {
		t.Errorf("got %v", got)
	}
}

func TestACountedSeriesStops(t *testing.T) {
	got := occurrences(day("2026-12-01 09:00"), time.Hour, rule("FREQ=DAILY;COUNT=3"), day("2026-12-01 00:00"), day("2026-12-31 00:00"), nil)
	if len(got) != 3 {
		t.Errorf("got %d occurrences, want 3", len(got))
	}
}

func TestAnOccurrenceThatStartedBeforeTheWindowButOverlapsIt(t *testing.T) {
	// 23:00–02:00 across midnight: the window starting at midnight must include it.
	got := occurrences(day("2026-12-03 23:00"), 3*time.Hour, rule("FREQ=DAILY"), day("2026-12-04 00:00"), day("2026-12-04 12:00"), nil)
	if len(got) != 1 || !got[0].Equal(day("2026-12-03 23:00")) {
		t.Errorf("got %v", got)
	}
}

func TestAnOccurrenceStartingExactlyAtTheWindowEndIsNotInIt(t *testing.T) {
	got := occurrences(day("2026-12-01 00:00"), time.Hour, rule("FREQ=DAILY"), day("2026-12-01 00:00"), day("2026-12-03 00:00"), nil)
	if len(got) != 2 {
		t.Errorf("got %v, want the 1st and 2nd only", got)
	}
}

// "Every Monday at 10:00" in Edmonton stays at 10:00 on the wall clock when
// the clocks change, which is a different UTC hour.
func TestOccurrencesKeepLocalTimeAcrossDST(t *testing.T) {
	loc, err := time.LoadLocation("America/Edmonton")
	if err != nil {
		t.Skip("no tz data")
	}
	start := time.Date(2026, 10, 26, 10, 0, 0, 0, loc).UTC() // Monday, still daylight time
	got := occurrences(start, time.Hour, rule("FREQ=WEEKLY"), day("2026-10-25 00:00"), day("2026-11-10 00:00"), loc)
	if len(got) != 3 {
		t.Fatalf("got %d occurrences: %v", len(got), got)
	}
	for _, g := range got {
		if h := g.In(loc).Hour(); h != 10 {
			t.Errorf("%v is %d:00 in Edmonton, want 10:00", g, h)
		}
	}
	if got[0].Hour() == got[2].Hour() {
		t.Error("the UTC hour should change when the clocks do")
	}
}
