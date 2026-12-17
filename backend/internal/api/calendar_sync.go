package api

import (
	"context"
	"log"
	"strings"
	"time"

	"it-platform/backend/internal/caldavclient"
	"it-platform/backend/internal/radicalefs"
)

// How often phone-made invitations are looked for. A minute is quick enough
// for "I just invited her from my phone" and cheap for a small company.
const inviteSyncEvery = time.Minute

// startInviteSync delivers invitations for events made in a phone or desktop
// calendar app. Those apps write straight to the calendar server, so the
// portal never sees the save and can't invite anyone at that moment (events
// saved in the portal are delivered right away by inviteAttendees). Instead
// this looks at every personal calendar once a minute.
func (s *Server) startInviteSync(ctx context.Context) {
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
}

// syncPhoneInvites does one pass. Only events with no portal "made by" mark
// are looked at: those are the ones made elsewhere, and a copy sitting in a
// guest's calendar (which carries the mark, or is on record in
// calendar_invites in case their app dropped it) is never mistaken for a new
// event. Attendees are matched to colleagues by email address; anyone else
// is ignored. Best effort: a failure is logged and tried again next minute.
func (s *Server) syncPhoneInvites(ctx context.Context) {
	baseURL, password, ok, err := s.calendarAccess(ctx)
	if err != nil || !ok {
		return
	}
	dir, ok, err := s.directoryClient(ctx)
	if err != nil || !ok {
		return
	}
	people, err := dir.ListUsers()
	if err != nil {
		log.Printf("invite sync: list users: %v", err)
		return
	}
	byEmail := map[string]string{}
	dup := map[string]bool{}
	for _, p := range people {
		e := strings.ToLower(strings.TrimSpace(p.Email))
		if e == "" {
			continue
		}
		if _, taken := byEmail[e]; taken {
			dup[e] = true // an address two people share can't say who is meant
		}
		byEmail[e] = p.Username
	}

	type key struct{ uid, who string }
	guestsOf := map[key][]string{} // (uid, organizer) -> who was sent a copy
	isCopy := map[key]bool{}       // (uid, guest)
	rows, err := s.DB.Query(ctx, `SELECT uid, organizer, guest FROM calendar_invites`)
	if err != nil {
		log.Printf("invite sync: read invites: %v", err)
		return
	}
	for rows.Next() {
		var uid, org, guest string
		if rows.Scan(&uid, &org, &guest) == nil {
			guestsOf[key{uid, org}] = append(guestsOf[key{uid, org}], guest)
			isCopy[key{uid, guest}] = true
		}
	}
	rows.Close()

	for _, p := range people {
		org := p.Username
		path := radicalefs.PersonalCalendarPath(org)
		events, err := caldavclient.ListRaw(ctx, baseURL, radicalefs.ServiceAccount, password, path)
		if err != nil {
			log.Printf("invite sync: read %s's calendar: %v", org, err)
			continue
		}
		present := map[string]bool{}
		for _, e := range events {
			present[e.UID] = true
			if caldavclient.RawCreatedBy(e.Cal) != "" || isCopy[key{e.UID, org}] {
				continue
			}
			var now []string
			for _, em := range caldavclient.RawAttendeeEmails(e.Cal) {
				if u, ok := byEmail[em]; ok && !dup[em] {
					now = append(now, u)
				}
			}
			added, kept, removed := diffAttendees(org, guestsOf[key{e.UID, org}], now)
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
					continue // not signed in yet: tried again next minute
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
		for k, guests := range guestsOf {
			if k.who == org && !present[k.uid] {
				s.dropInvites(ctx, baseURL, password, k.uid, org, guests)
			}
		}
	}
}

// dropInvites removes the copies of an event from the given guests'
// calendars and forgets they were invited.
func (s *Server) dropInvites(ctx context.Context, baseURL, password, uid, org string, guests []string) {
	if len(guests) == 0 {
		return
	}
	s.removeInvitations(ctx, baseURL, password, uid, org, guests)
	if _, err := s.DB.Exec(ctx, `DELETE FROM calendar_invites WHERE uid = $1 AND organizer = $2 AND guest = ANY($3)`, uid, org, guests); err != nil {
		log.Printf("invite sync: forget invites for %s: %v", uid, err)
	}
}
