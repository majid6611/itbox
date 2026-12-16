package api

// Support access: the client's admin lets support in for a while.
//
//	box (licence key)   POST /api/access/open, GET /api/access, POST /api/access/close
//	support (password)  POST /admin/api/access/claim, GET /admin/api/access, POST .../{id}/close
//	relay (relay token) GET  /relay/api/tunnels

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"it-platform/support/internal/store"
)

const (
	accessTTL     = 2 * time.Hour
	minAccessGap  = time.Minute // a licence may open a session at most this often
	maxAccessDay  = 10          // ...and this many times a day
	accessListMax = 100
)

// accessLicence is licenceID plus the checks every box-side access call needs:
// the caller must be the licence's live install, not an old or second one.
func (s *Server) accessLicence(w http.ResponseWriter, r *http.Request) (int64, string, bool) {
	lid, ok := s.licenceID(w, r)
	if !ok {
		return 0, "", false
	}
	id := r.Header.Get("X-Install-Id")
	if !validInstallID(id) {
		fail(w, http.StatusBadRequest, "install id required")
		return 0, "", false
	}
	if inUse(w, s.st.LicenceFree(lid, id, s.now(), takeoverAfter)) {
		return 0, "", false
	}
	return lid, id, true
}

func (s *Server) accessOpen(w http.ResponseWriter, r *http.Request) {
	lid, install, ok := s.accessLicence(w, r)
	if !ok {
		return
	}
	gap := minAccessGap
	if s.reportGap == 0 { // the test switch that turns off rate limits
		gap = 0
	}
	o, err := s.st.OpenAccess(lid, install, s.now(), accessTTL, gap, maxAccessDay)
	switch {
	case tooSoon(w, err):
		return
	case errors.Is(err, store.ErrTooMany):
		fail(w, http.StatusTooManyRequests, "too many support sessions today")
		return
	case errors.Is(err, store.ErrNoPort):
		fail(w, http.StatusServiceUnavailable, "support is busy, try again later")
		return
	case err != nil:
		fail(w, http.StatusInternalServerError, "try again later")
		return
	}
	a := o.Session
	writeJSON(w, http.StatusOK, map[string]any{
		"session_id": a.ID, "code": o.Code, "expires_at": a.ExpiresAt, "public_key": a.PublicKey,
		"tunnel": map[string]any{"user": a.TunnelUser, "secret": a.Secret, "port": a.Port},
	})
}

// accessState is what the box polls to know whether to keep its tunnel up.
func (s *Server) accessState(w http.ResponseWriter, r *http.Request) {
	lid, _, ok := s.accessLicence(w, r)
	if !ok {
		return
	}
	a, err := s.st.CurrentAccess(lid, s.now())
	if errors.Is(err, store.ErrNoActive) {
		writeJSON(w, http.StatusOK, map[string]any{"active": false})
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "try again later")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"active": true, "session_id": a.ID, "expires_at": a.ExpiresAt, "claimed": a.ClaimedAt != nil,
	})
}

func (s *Server) accessClose(w http.ResponseWriter, r *http.Request) {
	lid, _, ok := s.accessLicence(w, r)
	if !ok {
		return
	}
	err := s.st.CloseAccess(lid, "client", s.now())
	if err != nil && !errors.Is(err, store.ErrNoActive) {
		fail(w, http.StatusInternalServerError, "try again later")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true}) // closing twice is fine
}

// ---- support team ----

func (s *Server) accessClaim(w http.ResponseWriter, r *http.Request) {
	var in struct{ Code string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&in); err != nil || in.Code == "" {
		fail(w, http.StatusBadRequest, "code required")
		return
	}
	if s.claimsLocked() {
		fail(w, http.StatusTooManyRequests, "too many wrong codes, wait a minute")
		return
	}
	a, err := s.st.ClaimAccess(in.Code, s.now())
	if errors.Is(err, store.ErrBadCode) {
		s.claimFailed()
		fail(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}
	writeJSON(w, http.StatusOK, s.connection(a))
}

func (s *Server) connection(a store.AccessSession) map[string]any {
	return map[string]any{
		"ssh_jump": s.sshJump, "session_id": a.ID, "customer": a.Customer, "install_id": a.InstallID,
		"port": a.Port, "expires_at": a.ExpiresAt, "private_key": a.PrivateKey,
	}
}

// accessConnection gives a claimed, live session's details again.
func (s *Server) accessConnection(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	a, err := s.st.ClaimedAccess(id, s.now())
	if errors.Is(err, store.ErrNoActive) {
		fail(w, http.StatusNotFound, "no live claimed session")
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}
	writeJSON(w, http.StatusOK, s.connection(a))
}

func (s *Server) accessList(w http.ResponseWriter, r *http.Request) {
	l, err := s.st.AccessSessions(accessListMax, s.now())
	if err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}
	writeJSON(w, http.StatusOK, l)
}

func (s *Server) accessCloseByID(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := s.st.CloseAccessByID(id, "support", s.now()); errors.Is(err, store.ErrNoActive) {
		fail(w, http.StatusNotFound, "no live session with that id")
		return
	} else if err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// A global brake on guessing codes, like the one on sign-in: five wrong codes
// in a minute pause claiming for the rest of that minute.
func (s *Server) claimsLocked() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	cut := s.now().Add(-time.Minute)
	kept := s.badCodes[:0]
	for _, t := range s.badCodes {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	s.badCodes = kept
	return len(kept) >= 5
}

func (s *Server) claimFailed() {
	s.mu.Lock()
	s.badCodes = append(s.badCodes, s.now())
	s.mu.Unlock()
}

// ---- relay ----

// relayTunnels tells the relay which tunnel logins to accept right now. Only
// the relay, holding RELAY_TOKEN, may ask; with no token set the route is off.
func (s *Server) relayTunnels(w http.ResponseWriter, r *http.Request) {
	if s.relayToken == "" || subtle.ConstantTimeCompare([]byte(bearer(r)), []byte(s.relayToken)) != 1 {
		fail(w, http.StatusUnauthorized, "relay token required")
		return
	}
	t, err := s.st.ActiveTunnels(s.now())
	if err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}
	writeJSON(w, http.StatusOK, t)
}
