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
