package caldavclient

import (
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"
)

func found(t *testing.T, ics, q, now string) []string {
	t.Helper()
	cal, err := ical.NewDecoder(strings.NewReader(ics)).Decode()
	if err != nil {
		t.Fatal(err)
	}
	at, _ := time.Parse("2006-01-02", now)
	var out []string
	for _, e := range matches(cal, q, at) {
		out = append(out, e.Start.UTC().Format("2006-01-02 ")+e.Title)
	}
	return out
}

func TestSearchLooksAtTitleNotesAndPlace(t *testing.T) {
	// fromPhone: weekly from 10 December 2026, title, notes and location
	for _, q := range []string{"DENT", "bring card", "room 4"} {
		if got := found(t, fromPhone, q, "2026-12-01"); len(got) == 0 {
			t.Errorf("%q found nothing", q)
		}
	}
	if got := found(t, fromPhone, "plumber", "2026-12-01"); got != nil {
		t.Errorf("got %v", got)
	}
}

func TestARepeatingEventIsFoundOnceWithItsNextDate(t *testing.T) {
	got := strings.Join(found(t, phoneSeries, "standup", "2026-11-05"), "; ")
	// the 9th was deleted and the 16th moved; the moved date is its own entry
	want := "2026-11-17 Standup (Tuesday); 2026-11-30 Standup"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAFinishedSeriesIsFoundAtItsLastDate(t *testing.T) {
	ics := strings.Replace(phoneSeries, "RRULE:FREQ=WEEKLY", "RRULE:FREQ=WEEKLY;COUNT=2", 1)
	got := strings.Join(found(t, ics, "standup", "2030-01-01"), "; ")
	// newest first: the moved date, then the series at its last date
	if got != "2026-11-17 Standup (Tuesday); 2026-10-26 Standup" {
		t.Errorf("got %v", got)
	}
}

func TestUpcomingFirstThenNewestPast(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	at := func(month time.Month) Event {
		s := time.Date(2026, month, 1, 0, 0, 0, 0, time.UTC)
		return Event{Start: s, End: s.Add(time.Hour)}
	}
	evs := []Event{at(1), at(9), at(4), at(7)}
	SortForSearch(evs, now, times)
	var got []int
	for _, e := range evs {
		got = append(got, int(e.Start.Month()))
	}
	if got[0] != 7 || got[1] != 9 || got[2] != 4 || got[3] != 1 {
		t.Errorf("months = %v", got)
	}
}
