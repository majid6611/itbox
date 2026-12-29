package caldavclient

import (
	"it-platform/backend/internal/zone"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"
)

// withServerZone runs a test as on a Linux machine set to that zone.
func withServerZone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = old })
	return loc
}

func event(t *testing.T, lines string) *ical.Calendar {
	t.Helper()
	cal, err := ical.NewDecoder(strings.NewReader("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\nBEGIN:VEVENT\r\nUID:z\r\nDTSTAMP:20260101T000000Z\r\nSUMMARY:z\r\n" +
		lines + "END:VEVENT\r\nEND:VCALENDAR\r\n")).Decode()
	if err != nil {
		t.Fatal(err)
	}
	return cal
}

func TestATimeWithNoZoneIsTheServersTime(t *testing.T) {
	withServerZone(t, "Europe/Berlin") // UTC+1 in December
	cal := event(t, "DTSTART:20261207T100000\r\nDTEND:20261207T110000\r\nRRULE:FREQ=DAILY;COUNT=3\r\nEXDATE:20261208T100000\r\n")
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var got []string
	for _, e := range eventsIn(cal, from, from.AddDate(0, 1, 0)) {
		got = append(got, e.Start.UTC().Format("02 15:04Z"))
	}
	if s := strings.Join(got, ", "); s != "07 09:00Z, 09 09:00Z" {
		t.Errorf("got %s", s)
	}
}

func TestUTCTimesAndDatesDoNotMoveWithTheServer(t *testing.T) {
	withServerZone(t, "Asia/Tokyo")
	timed := readEvent(mainEvent(event(t, "DTSTART:20261207T100000Z\r\nDTEND:20261207T110000Z\r\n")))
	if got := timed.Start.UTC().Format("02 15:04"); got != "07 10:00" {
		t.Errorf("UTC time became %s", got)
	}
	day := readEvent(mainEvent(event(t, "DTSTART;VALUE=DATE:20261207\r\nDTEND;VALUE=DATE:20261208\r\n")))
	if !day.Start.Equal(time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("all-day date became %s", day.Start)
	}
}

func TestANoticeAboutAUTCEventUsesTheServersTime(t *testing.T) {
	withServerZone(t, "Asia/Tokyo")
	_, start, _, _, _ := RawSummary(event(t, "DTSTART:20261207T100000Z\r\nDTEND:20261207T110000Z\r\n"))
	if got := start.Format("15:04 MST"); got != "19:00 JST" {
		t.Errorf("got %s", got)
	}
}

func TestAChosenZoneReplacesTheServersZone(t *testing.T) {
	withServerZone(t, "Asia/Tokyo")
	if err := zone.Set("Europe/Berlin"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { zone.Set("") })
	got := readEvent(mainEvent(event(t, "DTSTART:20261207T100000\r\nDTEND:20261207T110000\r\n")))
	if s := got.Start.UTC().Format("15:04"); s != "09:00" {
		t.Errorf("got %s", s)
	}
}
