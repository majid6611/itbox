package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"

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

// employeeOf is the signed-in employee, or "" when there is no valid session.
func (s *Server) employeeOf(r *http.Request) string {
	c, err := r.Cookie("itp_employee_session")
	if err != nil || c.Value == "" {
		return ""
	}
	username, err := s.Employee.ValidateSession(r.Context(), c.Value)
	if err != nil {
		return ""
	}
	return username
}

func (s *Server) accessMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for prefix, moduleID := range portalPrefixes {
			if r.URL.Path != prefix && !strings.HasPrefix(r.URL.Path, prefix+"/") {
				continue
			}
			// Without a session the route itself answers "sign in".
			if s.Access != nil {
				if username := s.employeeOf(r); username != "" && !s.mayUse(r.Context(), username, moduleID) {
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
	var username string
	if r.URL.Query().Get("by") == "basic" {
		username, _, _ = r.BasicAuth()
	} else if s.Employee != nil {
		username = s.employeeOf(r)
	}
	if username != "" && !s.mayUse(r.Context(), username, r.URL.Query().Get("module")) {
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
