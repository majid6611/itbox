package app

import (
	"testing"
	"time"
)

var sunday = time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)

func TestWhen(t *testing.T) {
	for _, c := range []struct{ text, date, start, end string }{
		{"lunch tomorrow at noon", "2026-12-28", "12:00", "13:00"},
		{"meet Sara on Friday at 3pm", "2027-01-01", "15:00", "16:00"},
		{"dentist next monday 10:30 for 30 minutes", "2026-12-28", "10:30", "11:00"},
		{"review on Jan 5 from 2 to 3pm", "2027-01-05", "14:00", "15:00"},
		{"training 3rd of February 9am-11:30am", "2027-02-03", "09:00", "11:30"},
		{"call Bob in 3 days at 4", "2026-12-30", "16:00", "17:00"},
		{"workshop 11 to 1pm today", "2026-12-27", "11:00", "13:00"},
		{"submit the report by 2026-12-30", "2026-12-30", "", ""},
		{"party December 31, 2026 at 8 p.m.", "2026-12-31", "20:00", "21:00"},
		{"meeting tomorrow at 2pm\nmake it Thursday at 4pm", "2026-12-31", "16:00", "17:00"},
		{"meeting tomorrow at 2pm\n4pm instead", "2026-12-28", "16:00", "17:00"},
		{"order 2 to 3 boxes of paper", "", "", ""},
		{"save John 403 555 0100", "", "", ""},
		{"I may add 5 people", "", "", ""},
		{"meet in two weeks", "2027-01-10", "", ""},
	} {
		date, start, end, _ := when(c.text, sunday)
		if date != c.date || start != c.start || end != c.end {
			t.Errorf("%q: %q %q %q", c.text, date, start, end)
		}
	}
}

func TestWhatMightBeAPlan(t *testing.T) {
	for s, want := range map[string]bool{
		"remind me to order toner":                           true,
		"add a task: renew the domain":                       true,
		"meeting with Sara tomorrow at 3pm":                  true,
		"book the van on Friday":                             true,
		"put dentist in my calendar":                         true,
		"how many leave days can I carry over?":              false,
		"when is the meeting tomorrow?":                      false,
		"How do I add an event to my calendar?":              false,
		"cancel my appointment tomorrow at 3pm":              false,
		"add a new page to the wiki about the meeting rules": false,
		"can you add a meeting tomorrow at 3pm?":             true,
		"save John's number 587-555-0142":                    false,
		"add Sara Ahmadi from Acme, 403 555 010":             false,
	} {
		if mightBePlan(s) != want {
			t.Errorf("%q: want %v", s, want)
		}
	}
}

func TestTitles(t *testing.T) {
	for _, c := range []struct{ title, text, want string }{
		{"meeting with Sara", "schedule a meeting with Sara tomorrow at 3pm", "Meeting with Sara"},
		{"Call Bob tomorrow", "remind me to call Bob tomorrow", "Call Bob"},
		{"Quarterly budget review", "remind me to order toner on Friday", "Order toner"},
		{"", "add a task: renew the domain by Jan 5", "Renew the domain"},
		{"dentist", "put dentist in my calendar on Friday at 10am", "Dentist"},
	} {
		if got := called(c.title, c.text, sunday); got != c.want {
			t.Errorf("%q / %q: %q", c.title, c.text, got)
		}
	}
}

func TestWhatAddsToTheWaitingCard(t *testing.T) {
	for s, want := range map[string]bool{
		"make it 4pm":                        true,
		"move it to Friday":                  true,
		"4pm instead":                        true,
		"her email is sara@acme.com":         true,
		"add Ben 403 555 0100":               false,
		"schedule lunch tomorrow":            false,
		"remind me to order toner on Friday": false,
		"what happens tomorrow?":             false,
	} {
		if addsTo(s) != want {
			t.Errorf("%q: want %v", s, want)
		}
	}
}
