package api

import (
	"context"
	"encoding/base64"
	"errors"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"

	"it-platform/backend/internal/directory"
)

// Which modules a person's groups allow (see package access). The platform
// enforces it here for its own portal routes, and answers nginx for requests
// that go to a module.

// portalPrefixes are the portal routes this process serves itself for a
// module. Modules with their own service are checked by nginx.
var portalPrefixes = map[string]string{
	"/api/portal/files":    "fileshare-webdav",
	"/api/portal/office":   "fileshare-webdav",
	"/api/portal/calendar": "calendar-radicale",
	"/api/portal/contacts": "contacts-radicale",
}

const employeeCookie = "itp_employee_session"

const noAccessMessage = "You don't have access to this"

// ListGroups is the directory's groups, for the access rule.
func (s *Server) ListGroups(ctx context.Context) ([]directory.Group, error) {
	client, available, err := s.directoryClient(ctx)
	if err != nil {
		return nil, err
	}
	if !available {
		return nil, errors.New("the Identity module isn't running")
	}
	return client.ListGroups()
}

func (s *Server) mayUse(ctx context.Context, username, moduleID string) bool {
	ok, err := s.Access.Allowed(ctx, username, moduleID)
	if err != nil {
		log.Printf("module access: %v", err)
	}
	return ok
}

// employeesOf is who the request's session cookie signs in. The platform and
// the module services read cookies two ways, Go's reader and huma's (which,
// unlike Go's, has no limit on how many there are), so both are asked: a
// request must not look signed out here and signed in there.
func (s *Server) employeesOf(w http.ResponseWriter, r *http.Request) []string {
	var tokens []string
	if c, err := r.Cookie(employeeCookie); err == nil {
		tokens = append(tokens, c.Value)
	}
	if c, err := huma.ReadCookie(humachi.NewContext(&huma.Operation{}, r, w), employeeCookie); err == nil {
		tokens = append(tokens, c.Value)
	}
	var out []string
	for _, token := range slices.Compact(tokens) {
		if username, err := s.Employee.ValidateSession(r.Context(), token); token != "" && err == nil {
			out = append(out, username)
		}
	}
	return out
}

func (s *Server) anyRefused(ctx context.Context, usernames []string, moduleID string) bool {
	return slices.ContainsFunc(usernames, func(u string) bool { return !s.mayUse(ctx, u, moduleID) })
}

var plainCharset = regexp.MustCompile(`^=\s*"?(utf-?8|us-ascii|ascii|iso-?8859-1|latin-?1)"?\s*(;|$)`)

// basicUser is the user name a sync app or network drive signs in with.
// unreadable means there is a Basic sign-in this can't be sure of: the
// calendar server reads the header far more loosely than Go does (extra
// spaces, stray characters, and whatever character set the request names), so
// only the form real clients send is accepted. Passwords may be anything.
func basicUser(r *http.Request, moduleDecodesByCharset bool) (username string, unreadable bool) {
	values := r.Header.Values("Authorization")
	isBasic := func(v string) bool { return strings.HasPrefix(strings.ToLower(strings.TrimSpace(v)), "basic") }
	if !slices.ContainsFunc(values, isBasic) {
		return "", false
	}
	if len(values) != 1 || len(values[0]) < 6 || !strings.EqualFold(values[0][:6], "basic ") {
		return "", true
	}
	decoded, err := base64.StdEncoding.DecodeString(values[0][6:])
	if err != nil {
		return "", true
	}
	username, _, found := strings.Cut(string(decoded), ":")
	if !found || strings.IndexFunc(username, func(c rune) bool { return c < '!' || c > '~' }) >= 0 {
		return "", true
	}
	if moduleDecodesByCharset {
		for _, contentType := range r.Header.Values("Content-Type") {
			parts := strings.Split(strings.ToLower(contentType), "charset")
			for _, after := range parts[1:] {
				if !plainCharset.MatchString(after) {
					return "", true
				}
			}
		}
	}
	return username, false
}

func (s *Server) accessMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for prefix, moduleID := range portalPrefixes {
			if r.URL.Path != prefix && !strings.HasPrefix(r.URL.Path, prefix+"/") {
				continue
			}
			// Without a session the route itself answers "sign in".
			if s.Access != nil {
				if s.anyRefused(r.Context(), s.employeesOf(w, r), moduleID) {
					w.Header().Set("Content-Type", "application/problem+json")
					w.WriteHeader(http.StatusForbidden)
					w.Write([]byte(`{"title":"Forbidden","status":403,"detail":"` + noAccessMessage + `"}`))
					return
				}
			}
		}
		next.ServeHTTP(w, r)
		// Anything that may have changed who is in which group: forget the
		// cached memberships, or a new person would count as being in no group
		// (and so get everything) until the cache ran out.
		if r.Method != http.MethodGet && (strings.HasPrefix(r.URL.Path, "/api/users") || strings.HasPrefix(r.URL.Path, "/api/groups")) {
			s.Access.Invalidate()
		}
	})
}

// handleAccessCheck answers nginx's auth_request: 204 pass it on, 403 refuse.
// Never 401: a request without a session or a user name goes through, and the
// module asks for sign-in as it always has. by=basic reads the user name a
// phone or network drive sends without verifying it; the module checks the
// password for that same name.
func (s *Server) handleAccessCheck(w http.ResponseWriter, r *http.Request) {
	moduleID := r.URL.Query().Get("module")
	var usernames []string
	if r.URL.Query().Get("by") == "basic" {
		// The drive is written in Go and reads no character set.
		username, unreadable := basicUser(r, moduleID != "fileshare-webdav")
		if unreadable {
			if restricted, err := s.Access.Restricted(r.Context()); restricted {
				if err != nil {
					log.Printf("module access: %v", err)
				}
				w.WriteHeader(http.StatusForbidden)
				return
			}
		}
		if username != "" {
			usernames = []string{username}
		}
	} else if s.Employee != nil {
		usernames = s.employeesOf(w, r)
	}
	if s.anyRefused(r.Context(), usernames, moduleID) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// hideDenied removes from the portal's module list what this person may not
// use. Video stays: it is never checked.
func hideDenied(body *portalModulesBody, denied []string) {
	body.Denied = denied
	for _, id := range denied {
		if _, ok := body.Modules[id]; ok {
			body.Modules[id] = false
		}
	}
	if slices.Contains(denied, "calendar-radicale") {
		body.CalendarAvailable, body.CalendarCalDAVBaseURL = false, ""
	}
	if slices.Contains(denied, "contacts-radicale") {
		body.ContactsAvailable, body.ContactsCardDAVBaseURL = false, ""
	}
	if slices.Contains(denied, "fileshare-webdav") {
		body.FileShareHostname = ""
	}
}
