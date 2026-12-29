package caldavclient

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"
)

// A weekly event as a phone app writes it: reminder, location, its own time
// zone, one date skipped, one date moved, and guests invited by email.
const fromPhone = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Phone//EN\r\n" +
	"BEGIN:VEVENT\r\nUID:p1\r\nDTSTAMP:20261201T000000Z\r\nSUMMARY:Dentist\r\nDESCRIPTION:bring card\r\nLOCATION:Room 4\r\n" +
	"DTSTART;TZID=America/Edmonton:20261210T100000\r\nDURATION:PT1H\r\nRRULE:FREQ=WEEKLY\r\nEXDATE;TZID=America/Edmonton:20261217T100000\r\n" +
	"URL:geo:51.0,-114.0\r\nATTENDEE;CN=Bob;PARTSTAT=ACCEPTED:mailto:bob@example.com\r\n" +
	"BEGIN:VALARM\r\nACTION:DISPLAY\r\nDESCRIPTION:Reminder\r\nTRIGGER:-PT15M\r\nEND:VALARM\r\nEND:VEVENT\r\n" +
	"BEGIN:VEVENT\r\nUID:p1\r\nDTSTAMP:20261201T000000Z\r\nSUMMARY:Dentist (moved)\r\nRECURRENCE-ID;TZID=America/Edmonton:20261224T100000\r\n" +
	"DTSTART;TZID=America/Edmonton:20261223T100000\r\nDTEND;TZID=America/Edmonton:20261223T110000\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"

// asShown is the event the portal sends back when nothing was changed.
func asShown() Event {
	start := time.Date(2026, 12, 10, 17, 0, 0, 0, time.UTC) // 10:00 in Edmonton
	return Event{
		UID: "p1", Title: "Dentist", Description: "bring card", Start: start, End: start.Add(time.Hour),
		Attendees: []string{"Bob"}, Repeat: "weekly", TZ: "America/Toronto",
	}
}

func updated(t *testing.T, ev Event) string {
	t.Helper()
	cal, err := ical.NewDecoder(strings.NewReader(fromPhone)).Decode()
	if err != nil {
		t.Fatal(err)
	}
	applyEvent(cal, ev)
	var b bytes.Buffer
	if err := ical.NewEncoder(&b).Encode(cal); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func check(t *testing.T, got string, has, lacks []string) {
	t.Helper()
	for _, s := range has {
		if !strings.Contains(got, s) {
			t.Errorf("missing %q in\n%s", s, got)
		}
	}
	for _, s := range lacks {
		if strings.Contains(got, s) {
			t.Errorf("unwanted %q in\n%s", s, got)
		}
	}
}

func TestRenamingKeepsWhatTheFormDoesNotShow(t *testing.T) {
	ev := asShown()
	ev.Title = "Dentist renamed"
	check(t, updated(t, ev), []string{
		"SUMMARY:Dentist renamed", "BEGIN:VALARM", "TRIGGER:-PT15M", "LOCATION:Room 4",
		"DTSTART;TZID=America/Edmonton:20261210T100000", "DURATION:PT1H", "EXDATE;TZID=America/Edmonton:20261217T100000",
		"SUMMARY:Dentist (moved)", "URL:geo:51.0", "PARTSTAT=ACCEPTED", "mailto:bob@example.com",
		"X-ITBOX-TZ;VALUE=TEXT:America/Edmonton",
	}, []string{"attendee.invalid"})
}

func TestNewTimeStaysInTheEventsZone(t *testing.T) {
	ev := asShown()
	ev.Start, ev.End = ev.Start.Add(2*time.Hour), ev.End.Add(2*time.Hour)
	check(t, updated(t, ev),
		[]string{"DTSTART;TZID=America/Edmonton:20261210T120000", "DTEND;TZID=America/Edmonton:20261210T130000", "BEGIN:VALARM", "LOCATION:Room 4"},
		// the moved date belonged to the old time
		[]string{"DURATION", "Dentist (moved)"})
}

func TestChangingTheRepeatDropsTheOldExceptions(t *testing.T) {
	ev := asShown()
	ev.Repeat = "daily"
	check(t, updated(t, ev), []string{"RRULE:FREQ=DAILY", "BEGIN:VALARM"}, []string{"FREQ=WEEKLY", "EXDATE", "Dentist (moved)"})
}

func TestFieldsClearedOnTheFormAreRemoved(t *testing.T) {
	ev := asShown()
	ev.Description, ev.Attendees, ev.Repeat = "", nil, ""
	check(t, updated(t, ev), []string{"BEGIN:VALARM"}, []string{"DESCRIPTION:bring card", "ATTENDEE", "RRULE", "X-ITBOX-TZ"})
}

func TestTickingAColleagueAddsThem(t *testing.T) {
	ev := asShown()
	ev.Attendees = []string{"Bob", "sara"}
	check(t, updated(t, ev), []string{"mailto:bob@example.com", "mailto:sara@attendee.invalid"}, nil)
}
