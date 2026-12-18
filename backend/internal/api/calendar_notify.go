package api

import (
	"context"
	"fmt"
	"log"
	"time"
)

// inviteNotice is the chat message that tells a colleague they were invited:
// the title, when, and whether it repeats. The time carries its zone name
// (CET, UTC, ...) because the people involved may not share one.
func inviteNotice(title string, start, end time.Time, allDay, repeats bool) string {
	// The title is whatever the organizer typed; chat's own length limit
	// doesn't apply to a notice the platform writes, so keep it short here.
	if r := []rune(title); len(r) > 80 {
		title = string(r[:80]) + "…"
	}
	when := start.Format("Mon 2 Jan 2006")
	if !allDay {
		when += ", " + start.Format("15:04")
		if end.After(start) {
			if end.YearDay() == start.YearDay() && end.Year() == start.Year() {
				when += "–" + end.Format("15:04")
			} else {
				when += " – " + end.Format("Mon 2 Jan 15:04")
			}
		}
		when += " " + start.Format("MST")
	} else {
		when += " (all day)"
	}
	if repeats {
		when += ", repeating"
	}
	return fmt.Sprintf("📅 Invited you to “%s” — %s. It's in your calendar.", title, when)
}

// notifyInvited drops a direct message from the organizer into the invited
// colleague's chat, when the Chat module is running. It goes into the chat
// tables directly (the chat module shares this database) and then rings the
// chat_new_message channel so the chat service pushes it live to anyone who
// has chat open. Best effort: no chat, or a failure, never blocks the invite.
func (s *Server) notifyInvited(ctx context.Context, organizer, guest, text string) {
	st, ok, err := s.Modules.GetInstalled(ctx, "chat")
	if err != nil || !ok || st.Status != "running" {
		return
	}
	var id int64
	if err := s.DB.QueryRow(ctx,
		`INSERT INTO chat_messages (sender_username, recipient_username, content) VALUES ($1, $2, $3) RETURNING id`,
		organizer, guest, text).Scan(&id); err != nil {
		log.Printf("notify %s of invite: %v", guest, err)
		return
	}
	if _, err := s.DB.Exec(ctx, `SELECT pg_notify('chat_new_message', $1)`, fmt.Sprint(id)); err != nil {
		log.Printf("notify chat of message %d: %v", id, err)
	}
}

// recordInvite notes that a colleague was sent a copy of an event. A fresh
// invitation (including one sent again after being taken off the list) starts
// out not declined.
func (s *Server) recordInvite(ctx context.Context, uid, organizer, guest string) {
	if _, err := s.DB.Exec(ctx, `
		INSERT INTO calendar_invites (uid, organizer, guest) VALUES ($1,$2,$3)
		ON CONFLICT (uid, guest) DO UPDATE SET organizer = $2, declined = false`, uid, organizer, guest); err != nil {
		log.Printf("record invite of %s to %s: %v", guest, uid, err)
	}
}

// declinedBy maps event uid -> the colleagues who declined it, for events this
// person organized.
func (s *Server) declinedBy(ctx context.Context, organizer string) map[string][]string {
	out := map[string][]string{}
	rows, err := s.DB.Query(ctx, `SELECT uid, guest FROM calendar_invites WHERE organizer = $1 AND declined ORDER BY guest`, organizer)
	if err != nil {
		log.Printf("read declined invites: %v", err)
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var uid, guest string
		if rows.Scan(&uid, &guest) == nil {
			out[uid] = append(out[uid], guest)
		}
	}
	return out
}
