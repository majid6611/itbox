package caldavclient

import (
	"strings"
	"testing"

	"github.com/emersion/go-ical"
)

const phoneEvent = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Apple//EN\r\nBEGIN:VEVENT\r\nUID:p1\r\nDTSTAMP:20261217T100000Z\r\nDTSTART;TZID=Europe/Paris:20261220T100000\r\nDTEND;TZID=Europe/Paris:20261220T110000\r\nSUMMARY:Lunch\r\nATTENDEE;CN=Bob:mailto:Bob@Example.com\r\nATTENDEE:MAILTO:carol@example.com\r\nATTENDEE:mailto:bob@example.com\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"

func TestRawHelpers(t *testing.T) {
	cal, err := ical.NewDecoder(strings.NewReader(phoneEvent)).Decode()
	if err != nil {
		t.Fatal(err)
	}
	got := RawAttendeeEmails(cal)
	if len(got) != 2 || got[0] != "bob@example.com" || got[1] != "carol@example.com" {
		t.Fatalf("emails = %v", got)
	}
	if RawCreatedBy(cal) != "" {
		t.Fatal("phone event should have no creator")
	}
	cp, err := RawCopyFor(cal, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if RawCreatedBy(cp) != "alice" || RawCreatedBy(cal) != "" {
		t.Fatal("copy must be marked, original untouched")
	}
	cp2, _ := RawCopyFor(cal, "alice")
	if !RawSame(cp, cp2) || RawSame(cp, cal) {
		t.Fatal("RawSame")
	}
}
