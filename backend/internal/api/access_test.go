package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"

	"it-platform/backend/internal/audit"
	"it-platform/backend/internal/auth"
	"it-platform/backend/internal/db"
	"it-platform/backend/internal/directory"
	"it-platform/backend/internal/employee"
	"it-platform/backend/internal/testdb"
)

func TestSessionBoundaries(t *testing.T) {
	ctx, pool := t.Context(), testdb.New(t)
	if err := db.Migrate(ctx, pool, "", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO admin_users(email,password_hash) VALUES ('boss@example.test','fixture');
		INSERT INTO sessions(token,admin_user_id,expires_at) SELECT 'admin',id,now()+interval '1 hour' FROM admin_users;
		INSERT INTO employee_sessions(token,username,expires_at) VALUES ('employee','alice',now()+interval '1 hour')`); err != nil {
		t.Fatal(err)
	}
	s := &Server{DB: pool, Auth: auth.NewService(pool), Employee: employee.NewService(pool), Audit: audit.NewService(pool)}
	router := NewRouter(s)
	check := func(method, path, cookie string, want int) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader("{}"))
		req.Header.Set("Cookie", cookie)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("%s %s: want %d, got %d", method, path, want, rec.Code)
		}
	}
	for _, path := range []string{"/api/auth/me", "/api/users", "/api/settings", "/api/backup/config", "/api/audit"} {
		for _, cookie := range []string{"", "itp_employee_session=employee", "itp_session=employee"} {
			check("GET", path, cookie, 401)
		}
	}
	for _, path := range []string{"/api/portal/me", "/api/portal/modules", "/api/portal/vpn", "/api/portal/vpn/setup-file", "/api/portal/calendar/events"} {
		for _, cookie := range []string{"", "itp_session=admin", "itp_employee_session=admin"} {
			check("GET", path, cookie, 401)
		}
	}
	const both = "itp_session=admin; itp_employee_session=employee"
	check("POST", "/api/portal/logout", both, 200)
	check("GET", "/api/portal/me", both, 401)
	check("GET", "/api/auth/me", both, 200)
	check("POST", "/api/auth/logout", both, 200)
	check("GET", "/api/auth/me", both, 401)
	if _, err := pool.Exec(ctx, "ALTER TABLE sessions RENAME TO offline; ALTER TABLE employee_sessions RENAME TO employee_offline"); err != nil {
		t.Fatal(err)
	}
	check("POST", "/api/auth/logout", both, 500)
	check("POST", "/api/portal/logout", both, 500)
}

func TestCalendarEditPermissions(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/calendar")
		_, _ = w.Write([]byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:meeting\r\nX-ITBOX-CREATED-BY:alice\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"))
	}))
	defer server.Close()
	for _, tc := range []struct {
		calendar, user    string
		deleting, allowed bool
	}{
		{"company", "alice", false, true}, {"company", "bob", false, false},
		{"company", "bob", true, false}, {"personal", "bob", false, false},
		{"personal", "bob", true, true},
	} {
		_, err := requireEventEditor(t.Context(), server.URL, "fixture", tc.calendar, "/calendar/", "meeting", tc.user, tc.deleting)
		status, ok := err.(huma.StatusError)
		if (tc.allowed && err != nil) || (!tc.allowed && (!ok || status.GetStatus() != 403)) {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}

type groupFixture struct {
	memberships map[string]bool
	writes      int
}

func (g *groupFixture) RemoveUserFromGroup(user, group string) error {
	g.writes++
	delete(g.memberships, group)
	return nil
}

func (g *groupFixture) AddUserToGroup(user, group string) error {
	g.writes++
	if group == "offline" {
		return errors.New("directory write failed")
	}
	g.memberships[group] = true
	return nil
}

func TestSetGroups(t *testing.T) {
	groups := []directory.Group{{Name: "sales", Members: []string{"alice"}}, {Name: "hr"}, {Name: "offline"}}
	g := &groupFixture{memberships: map[string]bool{"sales": true}}
	if err := setGroups(g, groups, "alice", []string{"hr", "unknown"}); !errors.Is(err, errUnknownGroup) || g.writes != 0 {
		t.Fatal("an unknown group must leave memberships untouched")
	}
	if err := setGroups(g, groups, "alice", []string{"hr", "offline"}); err == nil || !g.memberships["sales"] || g.memberships["hr"] {
		t.Fatalf("a failed change must be undone: %v", g.memberships)
	}
	if err := setGroups(g, groups, "alice", []string{"sales", "hr"}); err != nil || !g.memberships["sales"] || !g.memberships["hr"] {
		t.Fatalf("should belong to both: %v %v", err, g.memberships)
	}
	groups[1].Members = []string{"alice"}
	if err := setGroups(g, groups, "alice", []string{"hr"}); err != nil || g.memberships["sales"] || !g.memberships["hr"] {
		t.Fatalf("unticked group should go: %v %v", err, g.memberships)
	}
}

// An empty path is refused only after the sign-in check, so 400 means the
// admin's session was recognised and 401 that it wasn't.
func TestBackupVersionRoutesSignIn(t *testing.T) {
	ctx, pool := t.Context(), testdb.New(t)
	if err := db.Migrate(ctx, pool, "", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO admin_users(email,password_hash) VALUES ('boss@example.test','fixture');
		INSERT INTO sessions(token,admin_user_id,expires_at) SELECT 'admin',id,now()+interval '1 hour' FROM admin_users`); err != nil {
		t.Fatal(err)
	}
	router := NewRouter(&Server{DB: pool, Auth: auth.NewService(pool), Employee: employee.NewService(pool), Audit: audit.NewService(pool)})
	for _, r := range []struct{ method, path, body string }{
		{"GET", "/api/backup/versions?path=", ""},
		{"POST", "/api/backup/restore-version", `{"path":""}`},
	} {
		for cookie, want := range map[string]int{"itp_session=admin": 400, "": 401, "itp_employee_session=admin": 401} {
			req := httptest.NewRequest(r.method, r.path, strings.NewReader(r.body))
			req.Header.Set("Cookie", cookie)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != want {
				t.Errorf("%s %s with %q: want %d, got %d", r.method, r.path, cookie, want, rec.Code)
			}
		}
	}
}
