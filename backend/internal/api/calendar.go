package api

import (
	"it-platform/backend/internal/zone"

	"context"
	"log"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"it-platform/backend/internal/caldavclient"
	"it-platform/backend/internal/radicalefs"
)

// bootstrapCalendar runs once, right after calendar-radicale's container
// starts — same shape as bootstrapComputeMesh: poll until the module
// reaches "running" (its own config, including the generated
// service_password, only exists once it does), then seed Radicale's two
// internal accounts and the shared company calendar. See
// radicalefs.Bootstrap's doc comment for why that specifically needs to
// happen now rather than lazily on first use.
func (s *Server) bootstrapCalendar(ctx context.Context) {
	deadline := time.Now().Add(2 * time.Minute)
	var config map[string]string
	for time.Now().Before(deadline) {
		st, ok, err := s.Modules.GetInstalled(ctx, "calendar-radicale")
		if err == nil && ok && st.Status == "running" {
			config = st.Config
			break
		}
		if !waitForRetry(ctx, 3*time.Second) {
			return
		}
	}
	if config == nil {
		log.Printf("calendar bootstrap: module never reached running, giving up")
		return
	}

	volume := s.Modules.VolumeName("calendar-radicale", "radicale_config")
	container := s.Modules.ContainerName("calendar-radicale", "radicale")
	addr := s.Modules.ServiceAddr("calendar-radicale", "radicale", 5232)
	baseURL := "http://" + addr

	if err := radicalefs.Bootstrap(ctx, s.Docker, volume, container, baseURL, config["service_password"]); err != nil {
		log.Printf("calendar bootstrap: %v", err)
		return
	}
	log.Printf("calendar bootstrap: complete")
}

// calendarAccess resolves whether calendar-radicale is installed and
// running, and if so the base URL and internal service credentials the
// backend uses for every portal-mediated event read/write — the same
// "platform-service" account for every employee, never their own
// personal Radicale login (that login exists only for native calendar
// app subscriptions, a path this backend never takes itself).
func (s *Server) calendarAccess(ctx context.Context) (baseURL, servicePassword string, available bool, err error) {
	status, ok, err := s.Modules.GetInstalled(ctx, "calendar-radicale")
	if err != nil {
		return "", "", false, err
	}
	if !ok || status.Status != "running" {
		return "", "", false, nil
	}
	servicePassword = status.Config["service_password"]
	if servicePassword == "" {
		return "", "", false, nil
	}
	addr := s.Modules.ServiceAddr("calendar-radicale", "radicale", 5232)
	return "http://" + addr, servicePassword, true, nil
}

// ensurePersonalCalendar provisions an employee's personal calendar if
// it's missing — see its one call site in portal.go's login handler for
// why login is the only place this can happen for a pre-existing
// employee. Best-effort and silent on any failure short of a real bug:
// the calendar module might not even be installed, which is the normal
// case for most deployments and logins.
func (s *Server) ensurePersonalCalendar(ctx context.Context, username, password string) {
	baseURL, servicePassword, available, err := s.calendarAccess(ctx)
	if err != nil || !available {
		return
	}
	path := radicalefs.PersonalCalendarPath(username)
	exists, err := caldavclient.CalendarExists(ctx, baseURL, radicalefs.ServiceAccount, servicePassword, path)
	if err != nil {
		log.Printf("check personal calendar for %s: %v", username, err)
		return
	}
	if exists {
		return
	}
	if err := s.syncCalendarLogin(ctx, username, password); err != nil {
		log.Printf("provision personal calendar for %s: %v", username, err)
	}
}

// validVideoCallURL rejects anything but a plain http(s) link — any
// employee can set this field on a company-calendar event another
// employee will later see rendered as a clickable link (Calendar.vue's
// edit modal), so an unvalidated value here is a stored XSS vector via a
// javascript: URI. Empty is fine (no video call attached).
func validVideoCallURL(raw string) bool {
	if raw == "" {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return u.Scheme == "http" || u.Scheme == "https"
}

// calendarPathFor maps this API's "company"|"personal" calendar
// selector to a real Radicale path — "personal" always resolves to the
// calling employee's own calendar, derived from their session, never a
// client-supplied username, so there's no way to reach anyone else's
// personal calendar through this endpoint.
var attendeeName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// cleanEventBody normalises and validates what an employee submitted before
// it is turned into an iCalendar file: a title is one line (the format
// can't hold a line break there, and passing one through used to fail
// with a server error), attendees are plain usernames, and a timed event
// has to end after it starts.
func cleanEventBody(b *CalendarEventBody) error {
	b.Title = strings.TrimSpace(strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(b.Title))
	if b.Title == "" {
		return huma.Error400BadRequest("title is required")
	}
	if !validVideoCallURL(b.VideoCallURL) {
		return huma.Error400BadRequest("video call link must be a plain http(s) URL")
	}
	switch b.Repeat {
	case "", "daily", "weekly", "monthly", "custom":
	default:
		return huma.Error400BadRequest(`repeat must be "daily", "weekly" or "monthly", or left out`)
	}
	if !b.AllDay && !b.End.After(b.Start) {
		return huma.Error400BadRequest("the event has to end after it starts")
	}
	for _, a := range b.Attendees {
		if !attendeeName.MatchString(a) {
			return huma.Error400BadRequest("attendees must be company usernames")
		}
	}
	return nil
}

// requireEventEditor lets anyone change their own personal events, but a
// company-calendar event only its creator — the creator is recorded on
// every event made here, and without this check the API ignored it. An
// event with no recorded creator (made from a phone's calendar app)
// stays open to everyone, as before. Returns 404 for an event that isn't
// there.
//
// An event someone else invited you to sits in your personal calendar as a
// copy of theirs (see inviteAttendees): you can't edit it — that would only
// make your copy differ from the real one — but you can remove it, which is
// how you decline.
func requireEventEditor(ctx context.Context, baseURL, password, calendar, path, uid, username string, deleting bool) (*caldavclient.Event, error) {
	existing, err := caldavclient.GetEvent(ctx, baseURL, radicalefs.ServiceAccount, password, path, uid)
	if err != nil {
		return nil, internalError("look up event", err)
	}
	if existing == nil {
		return nil, huma.Error404NotFound("no such event")
	}
	if existing.CreatedBy != "" && existing.CreatedBy != username {
		switch {
		case calendar == "company":
			return nil, huma.Error403Forbidden("only the person who created this event can change or delete it")
		case !deleting:
			return nil, huma.Error403Forbidden(existing.CreatedBy + " set up this event, so only they can change it — you can remove it from your calendar")
		}
	}
	return existing, nil
}

// invitedCalendar is where an invitation is delivered: the attendee's own
// personal calendar. It only exists once they have signed in to the portal
// once (see ensurePersonalCalendar); someone who never has is skipped.
func (s *Server) invitedCalendar(ctx context.Context, baseURL, password, attendee string) (string, bool) {
	path := radicalefs.PersonalCalendarPath(attendee)
	exists, err := caldavclient.CalendarExists(ctx, baseURL, radicalefs.ServiceAccount, password, path)
	if err != nil || !exists {
		return "", false
	}
	return path, true
}

// diffAttendees splits a new attendee list against the old one: who was just
// invited, who stays, and who was taken off. The organizer is never their
// own guest.
func diffAttendees(organizer string, old, now []string) (added, kept, removed []string) {
	was := map[string]bool{}
	for _, a := range old {
		was[a] = true
	}
	is := map[string]bool{}
	for _, a := range now {
		if a == organizer || is[a] {
			continue
		}
		is[a] = true
		if was[a] {
			kept = append(kept, a)
		} else {
			added = append(added, a)
		}
	}
	for _, a := range old {
		if a != organizer && !is[a] && !contains(removed, a) {
			removed = append(removed, a)
		}
	}
	return
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// inviteAttendees keeps the invited people's calendars in step with a
// personal event its organizer just saved: a copy appears in each new
// guest's calendar, copies of guests still invited are updated (unless the
// guest removed theirs — that's a decline and stays declined), and guests
// taken off lose theirs. Best effort: a failure for one guest is logged and
// doesn't undo the organizer's own save.
func (s *Server) inviteAttendees(ctx context.Context, baseURL, password string, ev caldavclient.Event, oldAttendees []string) {
	added, kept, removed := diffAttendees(ev.CreatedBy, oldAttendees, ev.Attendees)
	for _, a := range added {
		if path, ok := s.invitedCalendar(ctx, baseURL, password, a); ok {
			// Only personal events are shared out, so it is stored in the
			// organizer's own calendar.
			from, _ := calendarPathFor("personal", ev.CreatedBy)
			if err := caldavclient.CopyEvent(ctx, baseURL, radicalefs.ServiceAccount, password, from, path, ev.UID, ev.CreatedBy); err != nil {
				log.Printf("invite %s to %s: %v", a, ev.UID, err)
				continue
			}
			s.recordInvite(ctx, ev.UID, ev.CreatedBy, a)
			loc := eventZone(ev.TZ)
			s.notifyInvited(ctx, ev.CreatedBy, a, inviteNotice(ev.Title, ev.Start.In(loc), ev.End.In(loc), ev.AllDay, ev.Repeat != ""))
		}
	}
	for _, a := range kept {
		path, ok := s.invitedCalendar(ctx, baseURL, password, a)
		if !ok {
			continue
		}
		if copy, err := caldavclient.GetEvent(ctx, baseURL, radicalefs.ServiceAccount, password, path, ev.UID); err == nil && copy != nil {
			if err := caldavclient.UpdateEvent(ctx, baseURL, radicalefs.ServiceAccount, password, path, ev); err != nil {
				log.Printf("update %s's copy of %s: %v", a, ev.UID, err)
			}
		}
	}
	s.removeInvitations(ctx, baseURL, password, ev.UID, ev.CreatedBy, removed)
}

// removeInvitations deletes the copies of an event from the given guests'
// calendars — only copies the organizer made, never an unrelated event that
// happens to share an id.
func (s *Server) removeInvitations(ctx context.Context, baseURL, password, uid, organizer string, guests []string) {
	if len(guests) > 0 {
		if _, err := s.DB.Exec(ctx, `DELETE FROM calendar_invites WHERE uid = $1 AND organizer = $2 AND guest = ANY($3)`, uid, organizer, guests); err != nil {
			log.Printf("forget invites for %s: %v", uid, err)
		}
	}
	for _, a := range guests {
		path, ok := s.invitedCalendar(ctx, baseURL, password, a)
		if !ok {
			continue
		}
		copy, err := caldavclient.GetEvent(ctx, baseURL, radicalefs.ServiceAccount, password, path, uid)
		if err != nil || copy == nil || copy.CreatedBy != organizer {
			continue
		}
		if err := caldavclient.DeleteEvent(ctx, baseURL, radicalefs.ServiceAccount, password, path, uid); err != nil {
			log.Printf("remove %s's copy of %s: %v", a, uid, err)
		}
	}
}

// newRepeat is the repeat for a brand-new event: "custom" only means
// "keep what another app set up", and there is nothing to keep yet.
func newRepeat(r string) string {
	if r == "custom" {
		return ""
	}
	return r
}

// keptRepeat is the repeat to save when editing an event: what the form
// chose, except that a custom repeat (set up in another calendar app) can
// only be kept or replaced, never half-edited.
func keptRepeat(chosen string, existing *caldavclient.Event) string {
	if chosen == "custom" && (existing == nil || existing.Repeat != "custom") {
		return ""
	}
	return chosen
}

func calendarPathFor(kind, username string) (path string, ok bool) {
	switch kind {
	case "company":
		return radicalefs.CompanyCalendarPath, true
	case "personal":
		return radicalefs.PersonalCalendarPath(username), true
	default:
		return "", false
	}
}

type CalendarEventOut struct {
	UID         string    `json:"uid"`
	Calendar    string    `json:"calendar"` // "company" or "personal"
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	AllDay      bool      `json:"all_day"`
	CreatedBy   string    `json:"created_by,omitempty"`
	Attendees   []string  `json:"attendees,omitempty"`
	// Declined is which invited colleagues removed the event from their own
	// calendar. Only the person who made the event is told.
	Declined     []string `json:"declined,omitempty"`
	VideoCallURL string   `json:"video_call_url,omitempty"`
	// Repeat is "" (once), "daily", "weekly", "monthly", or "custom" (set up
	// in another calendar app). A repeating event is listed once per
	// occurrence; SeriesStart/SeriesEnd are the whole series' own start and
	// end, which is what editing it has to show and save.
	Repeat      string     `json:"repeat,omitempty"`
	SeriesStart *time.Time `json:"series_start,omitempty"`
	SeriesEnd   *time.Time `json:"series_end,omitempty"`
	// ChangedDate is one date of a repeating event that was changed on its
	// own in another app. The form edits whole series, so it is read-only.
	ChangedDate bool `json:"changed_date,omitempty"`
}

type SearchCalendarEventsInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	Q            string `query:"q" required:"true" minLength:"1" maxLength:"100"`
}

type ListCalendarEventsInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	Start        string `query:"start"`
	End          string `query:"end"`
}

type ListCalendarEventsOutput struct {
	Body struct {
		Available bool               `json:"available"`
		Events    []CalendarEventOut `json:"events"`
	}
}

type CalendarEventBody struct {
	Calendar     string    `json:"calendar"`
	Title        string    `json:"title"`
	Description  string    `json:"description"`
	Start        time.Time `json:"start"`
	End          time.Time `json:"end"`
	AllDay       bool      `json:"all_day"`
	Attendees    []string  `json:"attendees,omitempty"`
	VideoCallURL string    `json:"video_call_url,omitempty"`
	Repeat       string    `json:"repeat,omitempty" doc:"empty (once), daily, weekly, monthly — or custom to keep a repeat set up elsewhere"`
	// TimeZone is the sender's zone (like America/Edmonton), so a repeating
	// event keeps its clock time when daylight saving changes.
	TimeZone string `json:"time_zone,omitempty"`
}

type CreateCalendarEventInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	Body         CalendarEventBody
}

type CreateCalendarEventOutput struct {
	Body struct {
		UID string `json:"uid"`
	}
}

type UpdateCalendarEventInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	Calendar     string `path:"calendar"`
	UID          string `path:"uid"`
	Body         CalendarEventBody
}

type DeleteCalendarEventInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	Calendar     string `path:"calendar"`
	UID          string `path:"uid"`
}

type ListDirectoryUsersInput struct {
	SessionToken string `cookie:"itp_employee_session"`
}

type DirectoryUserOut struct {
	Username string `json:"username"`
	Name     string `json:"name"`
}

type ListDirectoryUsersOutput struct {
	Body struct {
		Users []DirectoryUserOut `json:"users"`
	}
}

// calendarEventOut is one event as the portal gets it.
func calendarEventOut(ev caldavclient.Event, kind string) CalendarEventOut {
	// Our own create/update handlers already reject anything but a plain
	// http(s) URL here — but the company calendar is also writable directly
	// via CalDAV (any employee's own Radicale login, see radicalefs.SyncUser),
	// which has no idea this field exists let alone that it should be
	// scheme-restricted. Re-checking on the way out is what actually closes
	// the javascript:-URI stored-XSS path, not the write-side check alone.
	videoCallURL := ev.VideoCallURL
	if !validVideoCallURL(videoCallURL) {
		videoCallURL = ""
	}
	row := CalendarEventOut{
		UID: ev.UID, Calendar: kind, Title: ev.Title, Description: ev.Description,
		Start: ev.Start, End: ev.End, AllDay: ev.AllDay, CreatedBy: ev.CreatedBy,
		Attendees: ev.Attendees, VideoCallURL: videoCallURL, Repeat: ev.Repeat,
		ChangedDate: ev.ChangedDate,
	}
	if ev.Repeat != "" && !ev.SeriesStart.IsZero() {
		ss, se := ev.SeriesStart, ev.SeriesEnd
		row.SeriesStart, row.SeriesEnd = &ss, &se
	}
	return row
}

// maxSearchResults keeps a one-letter search from returning years of events.
const maxSearchResults = 50

func registerCalendar(api huma.API, s *Server) {
	registerCalendarChanged(api, s)
	huma.Register(api, huma.Operation{
		OperationID: "list-directory-users-portal",
		Method:      "GET",
		Path:        "/api/portal/directory/users",
		Summary:     "List company employees (for picking event attendees) — usernames and display names only",
	}, func(ctx context.Context, in *ListDirectoryUsersInput) (*ListDirectoryUsersOutput, error) {
		if _, err := s.requireEmployeeAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		out := &ListDirectoryUsersOutput{}
		out.Body.Users = []DirectoryUserOut{}
		dirClient, available, err := s.directoryClient(ctx)
		if err != nil || !available {
			return out, nil
		}
		users, err := dirClient.ListUsers()
		if err != nil {
			return nil, internalError("list directory users", err)
		}
		for _, u := range users {
			out.Body.Users = append(out.Body.Users, DirectoryUserOut{Username: u.Username, Name: u.Name})
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-calendar-events",
		Method:      "GET",
		Path:        "/api/portal/calendar/events",
		Summary:     "List company + own personal calendar events in a date range",
	}, func(ctx context.Context, in *ListCalendarEventsInput) (*ListCalendarEventsOutput, error) {
		username, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		out := &ListCalendarEventsOutput{}
		out.Body.Events = []CalendarEventOut{}
		baseURL, password, available, err := s.calendarAccess(ctx)
		if err != nil {
			return nil, internalError("check calendar module", err)
		}
		out.Body.Available = available
		if !available {
			return out, nil
		}
		start, err := time.Parse(time.RFC3339, in.Start)
		if err != nil {
			return nil, huma.Error400BadRequest("invalid start")
		}
		end, err := time.Parse(time.RFC3339, in.End)
		if err != nil {
			return nil, huma.Error400BadRequest("invalid end")
		}

		declined := s.declinedBy(ctx, username)
		for _, kind := range []string{"company", "personal"} {
			path, _ := calendarPathFor(kind, username)
			events, err := caldavclient.ListEvents(ctx, baseURL, radicalefs.ServiceAccount, password, path, start, end)
			if err != nil {
				return nil, internalError("list "+kind+" calendar events", err)
			}
			for _, ev := range events {
				row := calendarEventOut(ev, kind)
				if kind == "personal" {
					row.Declined = declined[ev.UID]
				}
				out.Body.Events = append(out.Body.Events, row)
			}
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "search-calendar-events",
		Method:      "GET",
		Path:        "/api/portal/calendar/search",
		Summary:     "Search company + own personal calendar events at any date",
	}, func(ctx context.Context, in *SearchCalendarEventsInput) (*ListCalendarEventsOutput, error) {
		username, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		out := &ListCalendarEventsOutput{}
		out.Body.Events = []CalendarEventOut{}
		baseURL, password, available, err := s.calendarAccess(ctx)
		if err != nil {
			return nil, internalError("check calendar module", err)
		}
		out.Body.Available = available
		if !available {
			return out, nil
		}
		now := time.Now()
		for _, kind := range []string{"company", "personal"} {
			path, _ := calendarPathFor(kind, username)
			events, err := caldavclient.Search(ctx, baseURL, radicalefs.ServiceAccount, password, path, in.Q, now)
			if err != nil {
				return nil, internalError("search "+kind+" calendar", err)
			}
			for _, ev := range events {
				out.Body.Events = append(out.Body.Events, calendarEventOut(ev, kind))
			}
		}
		caldavclient.SortForSearch(out.Body.Events, now, func(e CalendarEventOut) (time.Time, time.Time) { return e.Start, e.End })
		if len(out.Body.Events) > maxSearchResults {
			out.Body.Events = out.Body.Events[:maxSearchResults]
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "create-calendar-event",
		Method:      "POST",
		Path:        "/api/portal/calendar/events",
		Summary:     "Create an event on the company calendar or the employee's own personal calendar",
	}, func(ctx context.Context, in *CreateCalendarEventInput) (*CreateCalendarEventOutput, error) {
		username, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		baseURL, password, available, err := s.calendarAccess(ctx)
		if err != nil {
			return nil, internalError("check calendar module", err)
		}
		if !available {
			return nil, huma.Error400BadRequest("the Calendar module isn't available")
		}
		path, ok := calendarPathFor(in.Body.Calendar, username)
		if !ok {
			return nil, huma.Error400BadRequest(`calendar must be "company" or "personal"`)
		}
		if err := cleanEventBody(&in.Body); err != nil {
			return nil, err
		}
		uid := uuid.NewString()
		ev := caldavclient.Event{
			UID: uid, Title: in.Body.Title, Description: in.Body.Description,
			Start: in.Body.Start, End: in.Body.End, AllDay: in.Body.AllDay, CreatedBy: username,
			Attendees: in.Body.Attendees, VideoCallURL: in.Body.VideoCallURL, Repeat: newRepeat(in.Body.Repeat), TZ: in.Body.TimeZone,
		}
		if err := caldavclient.PutEvent(ctx, baseURL, radicalefs.ServiceAccount, password, path, ev); err != nil {
			return nil, internalError("create event", err)
		}
		if in.Body.Calendar == "personal" {
			s.inviteAttendees(ctx, baseURL, password, ev, nil)
		}
		out := &CreateCalendarEventOutput{}
		out.Body.UID = uid
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "update-calendar-event",
		Method:      "PATCH",
		Path:        "/api/portal/calendar/events/{calendar}/{uid}",
		Summary:     "Update an event",
	}, func(ctx context.Context, in *UpdateCalendarEventInput) (*ModuleActionOutput, error) {
		username, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		baseURL, password, available, err := s.calendarAccess(ctx)
		if err != nil {
			return nil, internalError("check calendar module", err)
		}
		if !available {
			return nil, huma.Error400BadRequest("the Calendar module isn't available")
		}
		path, ok := calendarPathFor(in.Calendar, username)
		if !ok {
			return nil, huma.Error400BadRequest(`calendar must be "company" or "personal"`)
		}
		if err := cleanEventBody(&in.Body); err != nil {
			return nil, err
		}
		existing, err := requireEventEditor(ctx, baseURL, password, in.Calendar, path, in.UID, username, false)
		if err != nil {
			return nil, err
		}
		// PUT replaces the whole resource, so the original creator has to
		// be read back first or it's lost — falls back to whoever's
		// editing now for an event that predates this field (or one a
		// native CalDAV client created, which never sets it at all).
		createdBy := username
		if existing.CreatedBy != "" {
			createdBy = existing.CreatedBy
		}
		ev := caldavclient.Event{
			UID: in.UID, Title: in.Body.Title, Description: in.Body.Description,
			Start: in.Body.Start, End: in.Body.End, AllDay: in.Body.AllDay, CreatedBy: createdBy,
			Attendees: in.Body.Attendees, VideoCallURL: in.Body.VideoCallURL,
			Repeat: keptRepeat(in.Body.Repeat, existing), Recurrence: existing.Recurrence,
			TZ: firstNonEmpty(in.Body.TimeZone, existing.TZ),
		}
		if err := caldavclient.UpdateEvent(ctx, baseURL, radicalefs.ServiceAccount, password, path, ev); err != nil {
			return nil, internalError("update event", err)
		}
		if in.Calendar == "personal" {
			s.inviteAttendees(ctx, baseURL, password, ev, existing.Attendees)
		}
		out := &ModuleActionOutput{}
		out.Body.Success = true
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "delete-calendar-event",
		Method:      "DELETE",
		Path:        "/api/portal/calendar/events/{calendar}/{uid}",
		Summary:     "Delete an event",
	}, func(ctx context.Context, in *DeleteCalendarEventInput) (*ModuleActionOutput, error) {
		username, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		baseURL, password, available, err := s.calendarAccess(ctx)
		if err != nil {
			return nil, internalError("check calendar module", err)
		}
		if !available {
			return nil, huma.Error400BadRequest("the Calendar module isn't available")
		}
		path, ok := calendarPathFor(in.Calendar, username)
		if !ok {
			return nil, huma.Error400BadRequest(`calendar must be "company" or "personal"`)
		}
		existing, err := requireEventEditor(ctx, baseURL, password, in.Calendar, path, in.UID, username, true)
		if err != nil {
			return nil, err
		}
		if err := caldavclient.DeleteEvent(ctx, baseURL, radicalefs.ServiceAccount, password, path, in.UID); err != nil {
			return nil, internalError("delete event", err)
		}
		// The organizer deleting their event takes it off the guests'
		// calendars too; a guest removing their copy (declining) touches
		// only their own.
		if in.Calendar == "personal" && (existing.CreatedBy == "" || existing.CreatedBy == username) {
			s.removeInvitations(ctx, baseURL, password, in.UID, username, existing.Attendees)
		}
		out := &ModuleActionOutput{}
		out.Body.Success = true
		return out, nil
	})
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// eventZone is the zone to show an event's times in: the one its author
// worked in, or the office's when none was recorded.
func eventZone(name string) *time.Location {
	if loc, err := time.LoadLocation(name); err == nil && name != "" {
		return loc
	}
	return zone.Location()
}
