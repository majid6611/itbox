package caldavclient

import (
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"
)

// Mondays at 10:00 in Edmonton from 19 October 2026. The clocks change on
// 1 November. On the phone, the 9th was deleted, the 16th was moved to the
// 17th and the 23rd was cancelled.
const phoneSeries = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Phone//EN\r\n" +
	"BEGIN:VEVENT\r\nUID:s1\r\nDTSTAMP:20261001T000000Z\r\nSUMMARY:Standup\r\n" +
	"DTSTART;TZID=America/Edmonton:20261019T100000\r\nDTEND;TZID=America/Edmonton:20261019T103000\r\n" +
	"RRULE:FREQ=WEEKLY\r\nEXDATE;TZID=America/Edmonton:20261109T100000\r\nEND:VEVENT\r\n" +
	"BEGIN:VEVENT\r\nUID:s1\r\nDTSTAMP:20261001T000000Z\r\nSUMMARY:Standup (Tuesday)\r\nRECURRENCE-ID;TZID=America/Edmonton:20261116T100000\r\n" +
	"DTSTART;TZID=America/Edmonton:20261117T100000\r\nDTEND;TZID=America/Edmonton:20261117T103000\r\nEND:VEVENT\r\n" +
	"BEGIN:VEVENT\r\nUID:s1\r\nDTSTAMP:20261001T000000Z\r\nSUMMARY:Standup\r\nSTATUS:CANCELLED\r\nRECURRENCE-ID;TZID=America/Edmonton:20261123T100000\r\n" +
	"DTSTART;TZID=America/Edmonton:20261123T100000\r\nDTEND;TZID=America/Edmonton:20261123T103000\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"

// listed is what the web calendar gets for a window, as "day hour:minuteZ title".
func listed(t *testing.T, ics, from, to string) []string {
	t.Helper()
	cal, err := ical.NewDecoder(strings.NewReader(ics)).Decode()
	if err != nil {
		t.Fatal(err)
	}
	start, _ := time.Parse("2006-01-02", from)
	end, _ := time.Parse("2006-01-02", to)
	var out []string
	for _, e := range eventsIn(cal, start, end) {
		out = append(out, e.Start.UTC().Format("01-02 15:04Z ")+e.Title)
	}
	sort.Strings(out)
	return out
}

func TestPhoneSeriesShowsOnTheRightDatesAndTimes(t *testing.T) {
	got := strings.Join(listed(t, phoneSeries, "2026-11-01", "2026-12-01"), "\n")
	want := "11-02 17:00Z Standup\n11-17 17:00Z Standup (Tuesday)\n11-30 17:00Z Standup"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestMovedDateOutsideTheWindowIsNotListed(t *testing.T) {
	got := listed(t, phoneSeries, "2026-11-02", "2026-11-03")
	if len(got) != 1 {
		t.Errorf("got %v", got)
	}
}

// The form edits the whole series, so a single changed date must be marked:
// saving it from the form would overwrite every date.
func TestChangedDateIsMarked(t *testing.T) {
	cal, err := ical.NewDecoder(strings.NewReader(phoneSeries)).Decode()
	if err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	for _, e := range eventsIn(cal, from, from.AddDate(0, 1, 0)) {
		if moved := e.Title == "Standup (Tuesday)"; e.ChangedDate != moved {
			t.Errorf("%s %s: ChangedDate = %v", e.Start, e.Title, e.ChangedDate)
		}
	}
}

// Some apps store how long an event lasts instead of when it ends.
func TestAnEventWithADurationHasAnEnd(t *testing.T) {
	from := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	cal, err := ical.NewDecoder(strings.NewReader(fromPhone)).Decode()
	if err != nil {
		t.Fatal(err)
	}
	evs := eventsIn(cal, from, from.AddDate(0, 0, 1))
	if len(evs) != 1 || evs[0].End.Sub(evs[0].Start) != time.Hour {
		t.Errorf("got %+v", evs)
	}
}
