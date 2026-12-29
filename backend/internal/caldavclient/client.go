// Package caldavclient wraps the calendar-radicale module's CalDAV
// engine (Radicale) for the handful of operations this platform's own
// portal calendar needs: list events in a date range, create/update one,
// delete one, and create a new calendar collection. Built on
// github.com/emersion/go-webdav (RFC 4791 CalDAV client) rather than
// hand-rolled XML/iCalendar handling — unlike MeshCentral's control
// protocol earlier this session, a real, actively maintained Go client
// library exists for CalDAV, so there's no reason to reinvent it.
//
// Every behavior this package relies on (bcrypt-hashed htpasswd auth,
// the rights file's exact shape, MKCALENDAR's 409-on-exists semantics,
// DTSTAMP being mandatory) was confirmed against a real running Radicale
// container before being written here, not assumed from documentation
// alone — see the calendar-radicale module's own notes.
package caldavclient

import (
	"it-platform/backend/internal/zone"

	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"
	"github.com/teambition/rrule-go"
)

// propCreatedBy is a custom iCalendar X-property (the standard extension
// mechanism RFC 5545 itself defines — any name prefixed "X-" is fair
// game) recording which employee created an event, so the company
// calendar can color it by owner. Not one of go-ical's named constants
// since it isn't a standard property; Props.Text/SetText work on any
// property name regardless.
const propCreatedBy = "X-ITBOX-CREATED-BY"

// propTZ is the time zone a repeating event's times are meant in (for
// example America/Edmonton). Stored times are UTC, so without it "every
// Monday at 10:00" would slide an hour when the clocks change.
const propTZ = "X-ITBOX-TZ"

type Event struct {
	UID         string
	Title       string
	Description string
	Start       time.Time
	End         time.Time
	AllDay      bool
	CreatedBy   string
	// Attendees holds employee usernames, encoded as real ATTENDEE
	// properties (CN=username, a placeholder mailto: URI as the value —
	// ATTENDEE requires one, and username is this platform's identity
	// either way, not email) rather than a custom X-property: unlike
	// CreatedBy, this is standard iCalendar data a native CalDAV client
	// can already display meaningfully.
	Attendees []string
	// VideoCallURL is a video-jitsi room link, stored as the standard
	// VEVENT URL property — native CalDAV clients already know to surface
	// a event's URL as a tappable link, so this needs no custom encoding
	// either.
	VideoCallURL string

	// Repeat is how often the event repeats: "" (once), "daily", "weekly" or
	// "monthly" — the simple repeats this platform's own form offers — or
	// "custom" for a repeat another calendar app set up (every other
	// Tuesday, ten times, ...). Custom ones are shown on every date and
	// kept as they are when the portal re-saves the event, but not edited
	// here.
	Repeat string
	// TZ is the IANA zone a repeating event keeps its clock time in ("" = UTC).
	TZ string
	// Recurrence holds the repeat rule and the dates removed from it
	// (RRULE / EXDATE / RDATE) exactly as stored, so saving a custom series
	// again doesn't lose them.
	Recurrence []ical.Prop
	// SeriesStart and SeriesEnd are, for one occurrence of a repeating event
	// when listed, the start and end of the whole series (its first
	// occurrence) — what an edit form has to show and save.
	SeriesStart, SeriesEnd time.Time
	// ChangedDate marks one date of a repeating event that was changed on
	// its own (in another calendar app).
	ChangedDate bool
}

// simpleRepeats are the repeats the portal offers; the value is the RRULE.
var simpleRepeats = map[string]string{"daily": "FREQ=DAILY", "weekly": "FREQ=WEEKLY", "monthly": "FREQ=MONTHLY"}

// repeatName says which repeat an RRULE is: one of ours, or "custom".
func repeatName(rule string) string {
	rule = strings.ToUpper(strings.TrimSpace(rule))
	for name, r := range simpleRepeats {
		if rule == r {
			return name
		}
	}
	return "custom"
}

// recurrenceProps picks the repeat-related properties out of a VEVENT.
func recurrenceProps(c *ical.Component) (props []ical.Prop, repeat string) {
	for _, name := range []string{ical.PropRecurrenceRule, ical.PropExceptionDates, ical.PropRecurrenceDates} {
		for _, p := range c.Props.Values(name) {
			props = append(props, p)
		}
	}
	if r := c.Props.Get(ical.PropRecurrenceRule); r != nil {
		repeat = repeatName(r.Value)
	}
	return props, repeat
}

// parseICalTime reads a date or date-time value (as used in EXDATE).
// floating is the zone for a time written without one: the office's. A date with no time of day has no zone to apply.
func floating(p *ical.Prop) *time.Location {
	if p == nil || p.ValueType() == ical.ValueDate {
		return time.UTC
	}
	return zone.Location()
}

// parseICalTime reads one date or time value; one that isn't marked UTC is in
// loc, the zone its line named.
func parseICalTime(v string, loc *time.Location) (time.Time, bool) {
	v = strings.TrimSpace(v)
	for _, layout := range []string{"20060102T150405Z", "20060102T150405", "20060102"} {
		in := loc
		if strings.HasSuffix(v, "Z") || len(v) == len("20060102") {
			in = time.UTC // marked UTC, or a date with no time of day
		}
		if t, err := time.ParseInLocation(layout, v, in); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// occurrences lists when a repeating event happens inside [from, to): its
// own start repeated by the rule, minus the dates taken out of it. Each
// result is the start of one occurrence.
func occurrences(start time.Time, dur time.Duration, props []ical.Prop, from, to time.Time, loc *time.Location) []time.Time {
	if loc != nil {
		start = start.In(loc)
	}
	set := &rrule.Set{}
	for _, p := range props {
		zone := floating(&p)
		if name := p.Params.Get(ical.PropTimezoneID); validZone(name) {
			zone, _ = time.LoadLocation(name)
		}
		switch p.Name {
		case ical.PropRecurrenceRule:
			opt, err := rrule.StrToROption(p.Value)
			if err != nil {
				return []time.Time{start} // a rule we can't read: show it once
			}
			opt.Dtstart = start
			r, err := rrule.NewRRule(*opt)
			if err != nil {
				return []time.Time{start}
			}
			set.RRule(r)
		case ical.PropExceptionDates:
			for _, v := range strings.Split(p.Value, ",") {
				if t, ok := parseICalTime(v, zone); ok {
					set.ExDate(t)
				}
			}
		case ical.PropRecurrenceDates:
			for _, v := range strings.Split(p.Value, ",") {
				if t, ok := parseICalTime(v, zone); ok {
					set.RDate(t)
				}
			}
		}
	}
	set.DTStart(start)
	var out []time.Time
	for _, t := range set.Between(from.Add(-dur), to, true) {
		if !t.Before(to) {
			continue // the window is up to but not including its end
		}
		if t.Add(dur).After(from) || dur == 0 && !t.Before(from) {
			out = append(out, t.UTC())
		}
	}
	return out
}

func newHTTPClient(username, password string) *http.Client {
	// A timeout, so a calendar server that restarts mid-request can't leave a
	// caller (and anything waiting behind it) hanging forever.
	return &http.Client{Transport: basicAuthTransport{username: username, password: password}, Timeout: 60 * time.Second}
}

type basicAuthTransport struct {
	username, password string
}

func (t basicAuthTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req.SetBasicAuth(t.username, t.password)
	return http.DefaultTransport.RoundTrip(req)
}

func newCalDAVClient(baseURL, username, password string) (*caldav.Client, error) {
	hc := webdav.HTTPClientWithBasicAuth(newHTTPClient(username, password), username, password)
	return caldav.NewClient(hc, baseURL)
}

// isNotFound detects a 404 from go-webdav's own internal error type, which
// isn't exported (confirmed live: QueryCalendar against a missing
// collection returns a *internal.HTTPError this package can't name or
// type-assert against) — its Error() string reliably starts with the
// status line, which is the only thing left to match on.
func isNotFound(err error) bool {
	return err != nil && strings.HasPrefix(err.Error(), "404 ")
}

// CalendarExists checks whether a calendar collection is already there —
// cheap (one PROPFIND, no write, no container restart), so callers that
// only need to provision something once (see the portal login handler)
// can skip the expensive path entirely once it's already done.
func CalendarExists(ctx context.Context, baseURL, authUser, authPass, calendarPath string) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, "PROPFIND", baseURL+calendarPath, nil)
	if err != nil {
		return false, fmt.Errorf("build propfind request: %w", err)
	}
	req.Header.Set("Depth", "0")
	resp, err := newHTTPClient(authUser, authPass).Do(req)
	if err != nil {
		return false, fmt.Errorf("propfind %s: %w", calendarPath, err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusMultiStatus, http.StatusOK:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	default:
		return false, fmt.Errorf("propfind %s: unexpected status %d", calendarPath, resp.StatusCode)
	}
}

// EnsureCalendarAsOwner creates a calendar collection, authenticating AS
// the collection's own owner (username/password) rather than some other
// elevated account. This isn't optional: confirmed live that Radicale
// refuses to auto-vivify a principal's home collection ("/<user>/") for
// anyone but that principal itself, even for an account whose rights
// file entry otherwise grants it blanket access — a request from
// elsewhere gets a bare 409 with no rights-denial logged, which reads
// exactly like "already exists" unless you've seen the working case too.
// A 409 here is genuinely ambiguous between the two, so it's always
// treated as success — the one time that's wrong (some other real
// conflict) resurfaces immediately on the very next write anyway.
func EnsureCalendarAsOwner(ctx context.Context, baseURL, username, password, calendarPath, displayName string) error {
	hc := newHTTPClient(username, password)
	req, err := http.NewRequestWithContext(ctx, "MKCALENDAR", baseURL+calendarPath, nil)
	if err != nil {
		return fmt.Errorf("build mkcalendar request: %w", err)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("mkcalendar %s: %w", calendarPath, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusCreated || resp.StatusCode == http.StatusConflict {
		return nil
	}
	return fmt.Errorf("mkcalendar %s: unexpected status %d", calendarPath, resp.StatusCode)
}

// ListEvents fetches every VEVENT in calendarPath whose time range
// overlaps [start, end) — a plain REPORT calendar-query, the standard
// CalDAV way to ask "what happens in this window" without fetching every
// event ever created.
func ListEvents(ctx context.Context, baseURL, authUser, authPass, calendarPath string, start, end time.Time) ([]Event, error) {
	client, err := newCalDAVClient(baseURL, authUser, authPass)
	if err != nil {
		return nil, err
	}
	query := &caldav.CalendarQuery{
		CompRequest: caldav.CalendarCompRequest{
			Name: "VCALENDAR",
			Comps: []caldav.CalendarCompRequest{{
				Name:  "VEVENT",
				Props: []string{"UID", "SUMMARY", "DESCRIPTION", "DTSTART", "DTEND", propCreatedBy, "ATTENDEE", "URL", "RRULE", "EXDATE", "RDATE", "RECURRENCE-ID", "STATUS"},
			}},
		},
		CompFilter: caldav.CompFilter{
			Name:  "VCALENDAR",
			Comps: []caldav.CompFilter{{Name: "VEVENT", Start: start, End: end}},
		},
	}
	objs, err := client.QueryCalendar(ctx, calendarPath, query)
	if err != nil {
		if isNotFound(err) {
			// The collection itself doesn't exist yet — e.g. an employee
			// who existed before this module was installed and hasn't
			// logged into the portal since (see portal.go's login
			// handler, which is what actually creates it). "No calendar
			// yet" reads the same as "no events in it" to every caller
			// here, so this degrades instead of failing the whole
			// request — a company calendar's real events shouldn't
			// disappear behind one employee's personal calendar being
			// unprovisioned.
			return nil, nil
		}
		return nil, fmt.Errorf("query calendar %s: %w", calendarPath, err)
	}

	var events []Event
	for _, obj := range objs {
		if obj.Data == nil {
			continue
		}
		events = append(events, eventsIn(obj.Data, start, end)...)
	}
	return events, nil
}

// readEvent reads one VEVENT as it is stored.
func readEvent(child *ical.Component) Event {
	ev := Event{}
	ev.UID, _ = child.Props.Text(ical.PropUID)
	ev.Title, _ = child.Props.Text(ical.PropSummary)
	ev.Description, _ = child.Props.Text(ical.PropDescription)
	ev.CreatedBy, _ = child.Props.Text(propCreatedBy)
	ev.VideoCallURL, _ = child.Props.Text(ical.PropURL)
	for _, att := range child.Props.Values(ical.PropAttendee) {
		if cn := att.Params.Get(ical.ParamCommonName); cn != "" {
			ev.Attendees = append(ev.Attendees, cn)
		}
	}
	if dtStart := child.Props.Get(ical.PropDateTimeStart); dtStart != nil {
		ev.AllDay = dtStart.Params.Get(ical.ParamValue) == string(ical.ValueDate)
	}
	ev.Start, _ = child.Props.DateTime(ical.PropDateTimeStart, floating(child.Props.Get(ical.PropDateTimeStart)))
	// DTEND, or DTSTART plus DURATION: apps write either.
	ev.End, _ = (&ical.Event{Component: child}).DateTimeEnd(floating(child.Props.Get(ical.PropDateTimeStart)))
	ev.Recurrence, ev.Repeat = recurrenceProps(child)
	ev.TZ, _ = child.Props.Text(propTZ)
	ev.ChangedDate = child.Props.Get(ical.PropRecurrenceID) != nil
	return ev
}

// eventsIn lists what one stored calendar entry shows between start and end.
func eventsIn(cal *ical.Calendar, start, end time.Time) []Event {
	// Dates changed on their own are listed from their own entry, so the
	// repeat rule must not list them a second time.
	var changed []ical.Prop
	for _, child := range cal.Children {
		if p := child.Props.Get(ical.PropRecurrenceID); child.Name == ical.CompEvent && p != nil {
			skip := *p
			skip.Name = ical.PropExceptionDates
			changed = append(changed, skip)
		}
	}
	var events []Event
	for _, child := range cal.Children {
		if child.Name != ical.CompEvent {
			continue
		}
		ev := readEvent(child)
		if ev.UID == "" {
			continue
		}
		if ev.ChangedDate {
			status, _ := child.Props.Text(ical.PropStatus)
			if !strings.EqualFold(status, "CANCELLED") && ev.Start.Before(end) && ev.End.After(start) {
				events = append(events, ev)
			}
			continue
		}
		if ev.Repeat == "" {
			events = append(events, ev)
			continue
		}
		// A repeating event is one stored event that happens many
		// times: list each time it happens in the window.
		dur := ev.End.Sub(ev.Start)
		for _, at := range occurrences(ev.Start, dur, append(changed, ev.Recurrence...), start, end, eventLocation(ev)) {
			one := ev
			one.SeriesStart, one.SeriesEnd = ev.Start, ev.End
			one.Start, one.End = at, at.Add(dur)
			events = append(events, one)
		}
	}
	return events
}

// GetEvent fetches one event by UID, or (nil, nil) if it doesn't exist —
// used to read back CreatedBy before an update overwrites the resource,
// since PUT replaces the whole thing and there'd otherwise be nowhere
// left to carry that value forward from.
func GetEvent(ctx context.Context, baseURL, authUser, authPass, calendarPath, uid string) (*Event, error) {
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
	if obj.Data == nil {
		return nil, nil
	}
	if child := mainEvent(obj.Data); child != nil {
		ev := &Event{}
		ev.UID, _ = child.Props.Text(ical.PropUID)
		ev.CreatedBy, _ = child.Props.Text(propCreatedBy)
		for _, att := range child.Props.Values(ical.PropAttendee) {
			if cn := att.Params.Get(ical.ParamCommonName); cn != "" {
				ev.Attendees = append(ev.Attendees, cn)
			}
		}
		ev.Recurrence, ev.Repeat = recurrenceProps(child)
		ev.TZ, _ = child.Props.Text(propTZ)
		return ev, nil
	}
	return nil, nil
}

// PutEvent creates a new event (ev.UID freshly generated by the caller).
// To change an event that already exists use UpdateEvent: a CalDAV PUT
// replaces the whole resource.
func PutEvent(ctx context.Context, baseURL, authUser, authPass, calendarPath string, ev Event) error {
	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropVersion, "2.0")
	cal.Props.SetText(ical.PropProductID, "-//itbox//calendar//EN")
	applyEvent(cal, ev)
	return PutRaw(ctx, baseURL, authUser, authPass, calendarPath, ev.UID, cal)
}

// UpdateEvent saves the portal's changes into the event as it is stored, so
// what another calendar app put there (reminders, location, ...) survives.
// An event that doesn't exist yet is created.
func UpdateEvent(ctx context.Context, baseURL, authUser, authPass, calendarPath string, ev Event) error {
	cal, err := ListRawOne(ctx, baseURL, authUser, authPass, calendarPath, ev.UID)
	if err != nil {
		return err
	}
	if cal == nil {
		return PutEvent(ctx, baseURL, authUser, authPass, calendarPath, ev)
	}
	applyEvent(cal, ev)
	return PutRaw(ctx, baseURL, authUser, authPass, calendarPath, ev.UID, cal)
}

// mainEvent is the event itself, as opposed to the extra entries a repeating
// event has for single dates that were changed (those have a RECURRENCE-ID).
func mainEvent(cal *ical.Calendar) *ical.Component {
	for _, c := range cal.Children {
		if c.Name == ical.CompEvent && c.Props.Get(ical.PropRecurrenceID) == nil {
			return c
		}
	}
	return nil
}

// applyEvent writes the fields the portal edits into cal and leaves
// everything else as it was.
func applyEvent(cal *ical.Calendar, ev Event) {
	c := mainEvent(cal)
	if c == nil {
		c = ical.NewEvent().Component
		cal.Children = append(cal.Children, c)
	}
	existed := c.Props.Get(ical.PropDateTimeStart) != nil
	c.Props.SetText(ical.PropUID, ev.UID)
	// DTSTAMP is mandatory on every VEVENT (RFC 5545) — go-ical refuses
	// to encode one without it.
	c.Props.SetDateTime(ical.PropDateTimeStamp, time.Now().UTC())
	c.Props.SetText(ical.PropSummary, ev.Title)
	setText := func(name, value string) {
		if value == "" {
			c.Props.Del(name)
		} else {
			c.Props.SetText(name, value)
		}
	}
	setText(ical.PropDescription, ev.Description)
	setText(propCreatedBy, ev.CreatedBy)
	// A link the portal can't show (not http) was never offered for
	// editing, so an empty field doesn't mean "remove it".
	old, _ := c.Props.Text(ical.PropURL)
	if ev.VideoCallURL != "" {
		c.Props.SetText(ical.PropURL, ev.VideoCallURL)
	} else if strings.HasPrefix(old, "http://") || strings.HasPrefix(old, "https://") {
		c.Props.Del(ical.PropURL)
	}
	setAttendees(c, ev.Attendees)

	timesChanged := setTimes(c, ev)
	repeatChanged := setRepeat(c, ev) && existed
	// Changed single dates are tied to the old times; they no longer fit.
	if timesChanged || repeatChanged {
		kept := cal.Children[:0]
		for _, child := range cal.Children {
			if child.Name != ical.CompEvent || child.Props.Get(ical.PropRecurrenceID) == nil {
				kept = append(kept, child)
			}
		}
		cal.Children = kept
	}

	// The zone a repeating event keeps its clock time in.
	zone := ev.TZ
	if p := c.Props.Get(ical.PropDateTimeStart); p != nil && validZone(p.Params.Get(ical.PropTimezoneID)) {
		zone = p.Params.Get(ical.PropTimezoneID)
	}
	if c.Props.Get(ical.PropRecurrenceRule) != nil && !ev.AllDay && validZone(zone) {
		c.Props.SetText(propTZ, zone)
	} else {
		c.Props.Del(propTZ)
	}
}

// setAttendees keeps the stored line of everyone still invited (it may hold
// their email and answer), drops the unticked and adds the new ones.
func setAttendees(c *ical.Component, usernames []string) {
	want := map[string]bool{}
	for _, u := range usernames {
		want[u] = true
	}
	var lines []ical.Prop
	for _, p := range c.Props.Values(ical.PropAttendee) {
		// A line with no name isn't shown on the form, so it stays.
		cn := p.Params.Get(ical.ParamCommonName)
		if cn == "" || want[cn] {
			lines = append(lines, p)
			delete(want, cn)
		}
	}
	for _, u := range usernames {
		if !want[u] {
			continue
		}
		att := ical.NewProp(ical.PropAttendee)
		att.Params.Set(ical.ParamCommonName, u)
		att.Value = "mailto:" + u + "@attendee.invalid"
		lines = append(lines, *att)
	}
	c.Props.Del(ical.PropAttendee)
	for i := range lines {
		c.Props.Add(&lines[i])
	}
}

// setTimes writes start and end only when they differ from what is stored,
// and reports whether an existing event moved.
func setTimes(c *ical.Component, ev Event) bool {
	end := ev.End
	// An all-day event's DTEND is the day after its last day; Radicale
	// accepts DTEND == DTSTART but then never matches it in any range query.
	if ev.AllDay && !end.After(ev.Start) {
		end = ev.Start.AddDate(0, 0, 1)
	}
	oldStart := c.Props.Get(ical.PropDateTimeStart)
	if oldStart != nil {
		event := ical.Event{Component: c}
		from, err1 := event.DateTimeStart(floating(oldStart))
		to, err2 := event.DateTimeEnd(floating(oldStart))
		allDay := oldStart.ValueType() == ical.ValueDate
		if err1 == nil && err2 == nil && allDay == ev.AllDay && from.Equal(ev.Start) && to.Equal(end) {
			return false
		}
	}
	// Stay in the zone the event was written in, if it named one.
	loc := time.UTC
	if oldStart != nil {
		if name := oldStart.Params.Get(ical.PropTimezoneID); validZone(name) {
			loc, _ = time.LoadLocation(name)
		}
	}
	c.Props.Del(ical.PropDuration)
	for name, t := range map[string]time.Time{ical.PropDateTimeStart: ev.Start, ical.PropDateTimeEnd: end} {
		p := ical.NewProp(name)
		if ev.AllDay {
			p.SetDate(t)
		} else {
			p.SetDateTime(t.In(loc))
		}
		c.Props.Set(p)
	}
	return oldStart != nil
}

// setRepeat changes the repeat rule only when a different repeat was chosen,
// so skipped dates survive an edit. It reports whether it changed.
func setRepeat(c *ical.Component, ev Event) bool {
	rule := c.Props.Get(ical.PropRecurrenceRule)
	was := ""
	if rule != nil {
		was = repeatName(rule.Value)
	}
	if was == ev.Repeat {
		return false
	}
	c.Props.Del(ical.PropRecurrenceRule)
	c.Props.Del(ical.PropExceptionDates)
	c.Props.Del(ical.PropRecurrenceDates)
	if value, ok := simpleRepeats[ev.Repeat]; ok {
		r := ical.NewProp(ical.PropRecurrenceRule)
		r.Value = value
		c.Props.Set(r)
	} else if ev.Repeat == "custom" {
		for i := range ev.Recurrence {
			c.Props.Add(&ev.Recurrence[i])
		}
	}
	return true
}

// CopyEvent puts a whole event into another calendar, marked as made by
// organizer, so the guest gets everything in it and not only what the portal
// shows.
func CopyEvent(ctx context.Context, baseURL, authUser, authPass, fromPath, toPath, uid, organizer string) error {
	cal, err := ListRawOne(ctx, baseURL, authUser, authPass, fromPath, uid)
	if err != nil {
		return err
	}
	if cal == nil {
		return fmt.Errorf("copy event %s: not found in %s", uid, fromPath)
	}
	cp, err := RawCopyFor(cal, organizer)
	if err != nil {
		return err
	}
	return PutRaw(ctx, baseURL, authUser, authPass, toPath, uid, cp)
}

// DeleteEvent removes one event by UID.
func DeleteEvent(ctx context.Context, baseURL, authUser, authPass, calendarPath, uid string) error {
	hc := webdav.HTTPClientWithBasicAuth(newHTTPClient(authUser, authPass), authUser, authPass)
	client, err := webdav.NewClient(hc, baseURL)
	if err != nil {
		return err
	}
	if err := client.RemoveAll(ctx, calendarPath+uid+".ics"); err != nil {
		return fmt.Errorf("delete event %s: %w", uid, err)
	}
	return nil
}

// validZone reports whether name is a real IANA zone we can expand in.
func validZone(name string) bool {
	if name == "" || name == "UTC" {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}

// eventLocation is the zone a repeating timed event keeps its clock time in,
// or nil (UTC) for all-day events and ones saved without a zone.
func eventLocation(ev Event) *time.Location {
	if ev.AllDay || !validZone(ev.TZ) {
		return nil
	}
	loc, _ := time.LoadLocation(ev.TZ)
	return loc
}
