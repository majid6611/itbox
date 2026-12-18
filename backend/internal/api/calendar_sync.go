package api

import (
	"context"
	"crypto/subtle"
	"log"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"it-platform/backend/internal/caldavclient"
	"it-platform/backend/internal/directory"
	"it-platform/backend/internal/radicalefs"
)

// The full scan is only a safety net (it also runs once shortly after the
// platform starts, to catch what changed while it was down): day to day, the
// calendar server tells us the moment someone saves (see calendarChanged).
const inviteSyncEvery = time.Hour

// How long to wait after a change before reading the calendar, so a flurry of
// saves from one phone is read once.
const inviteSyncSettle = 2 * time.Second

// startInviteSync runs the safety-net scan and the worker that handles
// "this person's calendar changed" notices.
func (s *Server) startInviteSync(ctx context.Context) {
	s.changedKick = make(chan struct{}, 1)
	go func() {
		first := time.NewTimer(30 * time.Second)
		defer first.Stop()
		ticker := time.NewTicker(inviteSyncEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-first.C:
			case <-ticker.C:
			}
			s.syncPhoneInvites(ctx)
		}
	}()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.changedKick:
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(inviteSyncSettle):
			}
			for _, who := range s.takeChanged() {
				s.syncPhoneInvitesFor(ctx, who)
			}
		}
	}()
}

// noteChanged records that someone's calendar was changed by their own
// calendar app and wakes the worker.
func (s *Server) noteChanged(who string) {
	s.changedMu.Lock()
	if s.changed == nil {
		s.changed = map[string]bool{}
	}
	s.changed[who] = true
	s.changedMu.Unlock()
	select {
	case s.changedKick <- struct{}{}:
	default:
	}
}

func (s *Server) takeChanged() []string {
	s.changedMu.Lock()
	defer s.changedMu.Unlock()
	var out []string
	for who := range s.changed {
		out = append(out, who)
	}
	s.changed = nil
	return out
}

// inviteSync is the state of one pass: the people, which email is whose, and
// who has already been sent which event.
type inviteSync struct {
	s        *Server
	baseURL  string
	password string
	people   []directory.User
	byEmail  map[string]string
	dup      map[string]bool
	guestsOf map[inviteKey][]string // (uid, organizer) -> who was sent a copy
	isCopy   map[inviteKey]bool     // (uid, guest)
}

type inviteKey struct{ uid, who string }

func (s *Server) newInviteSync(ctx context.Context) (*inviteSync, bool) {
	baseURL, password, ok, err := s.calendarAccess(ctx)
	if err != nil || !ok {
		return nil, false
	}
	dir, ok, err := s.directoryClient(ctx)
	if err != nil || !ok {
		return nil, false
	}
	people, err := dir.ListUsers()
	if err != nil {
		log.Printf("invite sync: list users: %v", err)
		return nil, false
	}
	is := &inviteSync{s: s, baseURL: baseURL, password: password, people: people,
		byEmail: map[string]string{}, dup: map[string]bool{},
		guestsOf: map[inviteKey][]string{}, isCopy: map[inviteKey]bool{}}
	for _, p := range people {
		e := strings.ToLower(strings.TrimSpace(p.Email))
		if e == "" {
			continue
		}
		if _, taken := is.byEmail[e]; taken {
			is.dup[e] = true // an address two people share can't say who is meant
		}
		is.byEmail[e] = p.Username
	}
	rows, err := s.DB.Query(ctx, `SELECT uid, organizer, guest FROM calendar_invites`)
	if err != nil {
		log.Printf("invite sync: read invites: %v", err)
		return nil, false
	}
	defer rows.Close()
	for rows.Next() {
		var uid, org, guest string
		if rows.Scan(&uid, &org, &guest) == nil {
			is.guestsOf[inviteKey{uid, org}] = append(is.guestsOf[inviteKey{uid, org}], guest)
			is.isCopy[inviteKey{uid, guest}] = true
		}
	}
	return is, true
}

// syncPhoneInvites is the full pass over every employee. Only events with no
// portal "made by" mark are looked at: those are the ones made elsewhere, and
// a copy sitting in a guest's calendar (which carries the mark, or is on
// record in calendar_invites in case their app dropped it) is never mistaken
// for a new event. Attendees are matched to colleagues by email address;
// anyone else is ignored. Best effort: a failure is logged and tried again on
// the next pass.
func (s *Server) syncPhoneInvites(ctx context.Context) {
	s.inviteMu.Lock()
	defer s.inviteMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	is, ok := s.newInviteSync(ctx)
	if !ok {
		return
	}
	s.markDeclined(ctx, is.baseURL, is.password, "")
	for _, p := range is.people {
		is.organizer(ctx, p.Username)
	}
}

// syncPhoneInvitesFor is the quick pass after one person's calendar app saved
// something: their events (as organizer) and their own declines (as guest).
func (s *Server) syncPhoneInvitesFor(ctx context.Context, who string) {
	s.inviteMu.Lock()
	defer s.inviteMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	is, ok := s.newInviteSync(ctx)
	if !ok {
		return
	}
	for _, p := range is.people {
		if p.Username == who {
			is.organizer(ctx, who)
			s.markDeclined(ctx, is.baseURL, is.password, who)
			return
		}
	}
}

// organizer delivers, refreshes and withdraws the invitations for the events
// in one person's personal calendar.
func (is *inviteSync) organizer(ctx context.Context, org string) {
	s, baseURL, password := is.s, is.baseURL, is.password
	path := radicalefs.PersonalCalendarPath(org)
	events, err := caldavclient.ListRaw(ctx, baseURL, radicalefs.ServiceAccount, password, path)
	if err != nil {
		log.Printf("invite sync: read %s's calendar: %v", org, err)
		return
	}
	present := map[string]bool{}
	for _, e := range events {
		present[e.UID] = true
		if caldavclient.RawCreatedBy(e.Cal) != "" || is.isCopy[inviteKey{e.UID, org}] {
			continue
		}
		var now []string
		for _, em := range caldavclient.RawAttendeeEmails(e.Cal) {
			if u, ok := is.byEmail[em]; ok && !is.dup[em] {
				now = append(now, u)
			}
		}
		added, kept, removed := diffAttendees(org, is.guestsOf[inviteKey{e.UID, org}], now)
		if len(added)+len(kept)+len(removed) == 0 {
			continue
		}
		want, err := caldavclient.RawCopyFor(e.Cal, org)
		if err != nil {
			log.Printf("invite sync: copy %s: %v", e.UID, err)
			continue
		}
		for _, g := range added {
			gp, ok := s.invitedCalendar(ctx, baseURL, password, g)
			if !ok {
				continue // not signed in yet: tried again on a later pass
			}
			if err := caldavclient.PutRaw(ctx, baseURL, radicalefs.ServiceAccount, password, gp, e.UID, want); err != nil {
				log.Printf("invite sync: invite %s to %s: %v", g, e.UID, err)
				continue
			}
			tag, err := s.DB.Exec(ctx, `INSERT INTO calendar_invites (uid, organizer, guest) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, e.UID, org, g)
			if err != nil {
				log.Printf("invite sync: record %s for %s: %v", e.UID, g, err)
			} else if tag.RowsAffected() == 1 { // told once, however often the scan sees it
				title, st, en, allDay, repeats := caldavclient.RawSummary(e.Cal)
				s.notifyInvited(ctx, org, g, inviteNotice(title, st, en, allDay, repeats))
			}
		}
		for _, g := range kept {
			gp, ok := s.invitedCalendar(ctx, baseURL, password, g)
			if !ok {
				continue
			}
			// Only copies still there are updated; one the guest deleted
			// is a decline and stays declined.
			have, err := caldavclient.ListRawOne(ctx, baseURL, radicalefs.ServiceAccount, password, gp, e.UID)
			if err != nil || have == nil || caldavclient.RawCreatedBy(have) != org || caldavclient.RawSame(have, want) {
				continue
			}
			if err := caldavclient.PutRaw(ctx, baseURL, radicalefs.ServiceAccount, password, gp, e.UID, want); err != nil {
				log.Printf("invite sync: update %s's copy of %s: %v", g, e.UID, err)
			}
		}
		s.dropInvites(ctx, baseURL, password, e.UID, org, removed)
	}
	// Events the organizer deleted in their app: take the copies back.
	for k, guests := range is.guestsOf {
		if k.who == org && !present[k.uid] {
			s.dropInvites(ctx, baseURL, password, k.uid, org, guests)
		}
	}
}

// dropInvites removes the copies of an event from the given guests'
// calendars and forgets they were invited.
func (s *Server) dropInvites(ctx context.Context, baseURL, password, uid, org string, guests []string) {
	s.removeInvitations(ctx, baseURL, password, uid, org, guests)
}

// markDeclined notices invitations whose copy the guest deleted from their own
// calendar — that is how a guest declines — so the organizer can be shown it.
// A guest whose calendar can't be read right now is left alone rather than
// counted as having declined everything.
func (s *Server) markDeclined(ctx context.Context, baseURL, password, onlyGuest string) {
	rows, err := s.DB.Query(ctx, `SELECT guest, uid FROM calendar_invites WHERE NOT declined AND ($1 = '' OR guest = $1)`, onlyGuest)
	if err != nil {
		log.Printf("invite sync: read invites: %v", err)
		return
	}
	pending := map[string][]string{}
	for rows.Next() {
		var guest, uid string
		if rows.Scan(&guest, &uid) == nil {
			pending[guest] = append(pending[guest], uid)
		}
	}
	rows.Close()
	for guest, uids := range pending {
		path, ok := s.invitedCalendar(ctx, baseURL, password, guest)
		if !ok {
			continue
		}
		events, err := caldavclient.ListRaw(ctx, baseURL, radicalefs.ServiceAccount, password, path)
		if err != nil {
			continue
		}
		have := map[string]bool{}
		for _, e := range events {
			have[e.UID] = true
		}
		for _, uid := range uids {
			if !have[uid] {
				if _, err := s.DB.Exec(ctx, `UPDATE calendar_invites SET declined = true WHERE uid = $1 AND guest = $2`, uid, guest); err != nil {
					log.Printf("invite sync: mark %s declined %s: %v", guest, uid, err)
				}
			}
		}
	}
}

type CalendarChangedInput struct {
	Key  string `header:"X-Service-Key"`
	User string `query:"user"`
}

// registerCalendarChanged is the one door the calendar server knocks on: its
// storage hook calls it after every change with the name of the account that
// made the change. Only the calendar module's own secret opens it, and it only
// ever queues a read of that person's calendar — it carries no data.
func registerCalendarChanged(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "calendar-changed",
		Method:      "GET",
		Path:        "/api/internal/calendar-changed",
		Summary:     "Calendar server notice: someone's calendar was changed in their own calendar app",
		Hidden:      true,
	}, func(ctx context.Context, in *CalendarChangedInput) (*struct{}, error) {
		_, secret, ok, err := s.calendarAccess(ctx)
		if err != nil || !ok || secret == "" || subtle.ConstantTimeCompare([]byte(in.Key), []byte(secret)) != 1 {
			return nil, huma.Error404NotFound("not found")
		}
		// The platform's own writes (the portal, the invitation copies) come
		// from its service account and were already handled.
		if in.User != "" && in.User != radicalefs.ServiceAccount && validUsername.MatchString(in.User) {
			s.noteChanged(in.User)
		}
		return nil, nil
	})
}
