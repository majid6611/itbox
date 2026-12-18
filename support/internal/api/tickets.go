package api

// Support tickets. A licensed install's admin opens a ticket and replies to
// support's answers (the platform calls /api/tickets with the licence key);
// support reads and answers in the dashboard (/admin/api/tickets). The
// platform never decides who may see what: a licence only ever sees its own
// tickets, and the receiver refuses anything that isn't a valid licence.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"it-platform/support/internal/store"
)

const maxTicketRequest = 16 << 10

// notify tells the alert channel (Telegram, Slack, ...) without making the
// person who just wrote wait for it. Nothing happens when alerts aren't set up.
func (s *Server) notify(text string) {
	send := s.send
	if send == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = send(ctx, text)
	}()
}

func badTicket(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, store.ErrBadTicket) {
		return false
	}
	fail(w, http.StatusBadRequest, fmt.Sprintf("A title (up to %d characters) and a description (up to %d) are required.", store.MaxTitle, store.MaxTicketBody))
	return true
}

// ---- the licensed install ----

func (s *Server) clientTickets(w http.ResponseWriter, r *http.Request) {
	lid, ok := s.licenceID(w, r)
	if !ok {
		return
	}
	list, err := s.st.TicketsFor(lid)
	if err != nil {
		fail(w, http.StatusInternalServerError, "try again later")
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) clientNewTicket(w http.ResponseWriter, r *http.Request) {
	lid, ok := s.licenceID(w, r)
	if !ok {
		return
	}
	installID := r.Header.Get("X-Install-Id")
	if !validInstallID(installID) {
		fail(w, http.StatusBadRequest, "install id required")
		return
	}
	var in struct {
		Title      string `json:"title"`
		Body       string `json:"body"`
		Severity   string `json:"severity"`
		AttachFile bool   `json:"attach_file"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxTicketRequest)).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "not a valid ticket")
		return
	}
	id, err := s.st.CreateTicket(lid, installID, in.Title, in.Body, in.Severity, in.AttachFile, s.now(), takeoverAfter)
	if inUse(w, err) || tooSoon(w, err) || badTicket(w, err) {
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "try again later")
		return
	}
	if t, err := s.st.Ticket(id); err == nil {
		urgent := ""
		if t.Severity == "urgent" {
			urgent = " [URGENT]"
		}
		s.notify(fmt.Sprintf("New ticket #%d from %s%s: %s", t.ID, t.Customer, urgent, t.Title))
	}
	writeJSON(w, http.StatusOK, map[string]int64{"id": id})
}

func (s *Server) clientTicketReply(w http.ResponseWriter, r *http.Request) {
	lid, ok := s.licenceID(w, r)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var in struct {
		Body string `json:"body"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxTicketRequest)).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "not a valid message")
		return
	}
	err := s.st.CustomerReply(lid, id, in.Body, s.now())
	if errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "no such ticket")
		return
	}
	if tooSoon(w, err) || badTicket(w, err) {
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "try again later")
		return
	}
	if t, err := s.st.Ticket(id); err == nil {
		s.notify(fmt.Sprintf("Reply on ticket #%d from %s: %s", t.ID, t.Customer, t.Title))
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- support ----

func (s *Server) adminTickets(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.AllTickets(r.URL.Query().Get("status"))
	if err != nil {
		fail(w, http.StatusInternalServerError, "try again later")
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) adminTicketReply(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var in struct {
		Body string `json:"body"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxTicketRequest)).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "not a valid message")
		return
	}
	err := s.st.SupportReply(id, in.Body, s.now())
	if errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "no such ticket")
		return
	}
	if badTicket(w, err) {
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "try again later")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) adminTicketStatus(status string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		err := s.st.SetTicketStatus(id, status, s.now())
		if errors.Is(err, store.ErrNotFound) {
			fail(w, http.StatusNotFound, "no such ticket")
			return
		}
		if err != nil {
			fail(w, http.StatusInternalServerError, "try again later")
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}
