package caldavclient

import (
	"it-platform/backend/internal/zone"

	"bytes"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-webdav/caldav"
)

// RawEvent is one calendar resource exactly as the calendar server holds it,
// for code that has to copy an event made in another calendar app without
// losing anything that app put in it.
type RawEvent struct {
	UID string
	Cal *ical.Calendar
}

// ListRaw returns every event resource in a calendar, whole. A calendar that
// doesn't exist yet reads as empty.
func ListRaw(ctx context.Context, baseURL, authUser, authPass, calendarPath string) ([]RawEvent, error) {
	client, err := newCalDAVClient(baseURL, authUser, authPass)
	if err != nil {
		return nil, err
	}
	objs, err := client.QueryCalendar(ctx, calendarPath, &caldav.CalendarQuery{
		CompRequest: caldav.CalendarCompRequest{Name: "VCALENDAR", AllProps: true, AllComps: true},
		CompFilter:  caldav.CompFilter{Name: "VCALENDAR", Comps: []caldav.CompFilter{{Name: "VEVENT"}}},
	})
	if err != nil {
		if isNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("query calendar %s: %w", calendarPath, err)
	}
	var out []RawEvent
	for _, obj := range objs {
		if obj.Data == nil {
			continue
		}
		for _, child := range obj.Data.Children {
			if child.Name != ical.CompEvent {
				continue
			}
			if uid, _ := child.Props.Text(ical.PropUID); uid != "" {
				out = append(out, RawEvent{UID: uid, Cal: obj.Data})
				break
			}
		}
	}
	return out, nil
}

// PutRaw writes a whole calendar resource under the given UID.
func PutRaw(ctx context.Context, baseURL, authUser, authPass, calendarPath, uid string, cal *ical.Calendar) error {
	client, err := newCalDAVClient(baseURL, authUser, authPass)
	if err != nil {
		return err
	}
	if _, err := client.PutCalendarObject(ctx, calendarPath+uid+".ics", cal); err != nil {
		return fmt.Errorf("put event %s: %w", uid, err)
	}
	return nil
}

// RawCreatedBy is who the portal recorded as having made the event, or ""
// for an event made in another calendar app.
func RawCreatedBy(cal *ical.Calendar) string {
	for _, c := range cal.Children {
		if c.Name == ical.CompEvent {
			if v, _ := c.Props.Text(propCreatedBy); v != "" {
				return v
			}
		}
	}
	return ""
}

// RawAttendeeEmails lists the lower-cased email addresses on an event's
// ATTENDEE lines — what a phone or desktop calendar app writes when someone
// is invited there.
func RawAttendeeEmails(cal *ical.Calendar) []string {
	var out []string
	seen := map[string]bool{}
	for _, c := range cal.Children {
		if c.Name != ical.CompEvent {
			continue
		}
		for _, p := range c.Props.Values(ical.PropAttendee) {
			v := strings.TrimSpace(p.Value)
			if len(v) < 8 || !strings.EqualFold(v[:7], "mailto:") {
				continue
			}
			e := strings.ToLower(strings.TrimSpace(v[7:]))
			if e != "" && !seen[e] {
				seen[e] = true
				out = append(out, e)
			}
		}
	}
	return out
}

// RawCopyFor returns a copy of an event marked as made by organizer, which is
// what puts it in the read-only, remove-to-decline state in the guest's
// calendar. The original is left untouched.
func RawCopyFor(cal *ical.Calendar, organizer string) (*ical.Calendar, error) {
	var buf bytes.Buffer
	if err := ical.NewEncoder(&buf).Encode(cal); err != nil {
		return nil, err
	}
	cp, err := ical.NewDecoder(&buf).Decode()
	if err != nil {
		return nil, err
	}
	for _, c := range cp.Children {
		if c.Name == ical.CompEvent {
			c.Props.SetText(propCreatedBy, organizer)
		}
	}
	return cp, nil
}

// RawSame reports whether two calendar resources hold the same event.
func RawSame(a, b *ical.Calendar) bool {
	var x, y bytes.Buffer
	if ical.NewEncoder(&x).Encode(a) != nil || ical.NewEncoder(&y).Encode(b) != nil {
		return false
	}
	return x.String() == y.String()
}

// ListRawOne returns one event resource whole, or nil if there is none.
func ListRawOne(ctx context.Context, baseURL, authUser, authPass, calendarPath, uid string) (*ical.Calendar, error) {
	client, err := newCalDAVClient(baseURL, authUser, authPass)
	if err != nil {
		return nil, err
	}
	obj, err := client.GetCalendarObject(ctx, calendarPath+uid+".ics")
	if err != nil {
		if isNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("get event %s: %w", uid, err)
	}
	return obj.Data, nil
}

// RawSummary is what a chat notice about an event needs: its title, when it
// starts and ends (in the zone the event was written in, so the zone name
// printed with them is the one its author meant), and whether it repeats.
func RawSummary(cal *ical.Calendar) (title string, start, end time.Time, allDay, repeats bool) {
	for _, c := range cal.Children {
		if c.Name != ical.CompEvent {
			continue
		}
		title, _ = c.Props.Text(ical.PropSummary)
		start, _ = c.Props.DateTime(ical.PropDateTimeStart, floating(c.Props.Get(ical.PropDateTimeStart)))
		end, _ = c.Props.DateTime(ical.PropDateTimeEnd, floating(c.Props.Get(ical.PropDateTimeStart)))
		if p := c.Props.Get(ical.PropDateTimeStart); p != nil {
			allDay = p.Params.Get(ical.ParamValue) == string(ical.ValueDate)
		}
		// A time stored as UTC names no place: tell it in the office's time.
		if !allDay && start.Location() == time.UTC {
			start, end = start.In(zone.Location()), end.In(zone.Location())
		}
		repeats = c.Props.Get(ical.PropRecurrenceRule) != nil
		return
	}
	return
}
