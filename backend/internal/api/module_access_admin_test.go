package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"it-platform/backend/internal/access"
	"it-platform/backend/internal/directory"
)

type adminFixture struct {
	*accessFixture
	admin    string
	restarts int
}

func newAdminFixture(t *testing.T) *adminFixture {
	t.Helper()
	f := &adminFixture{accessFixture: newAccessFixture(t)}
	ctx := t.Context()
	if err := f.s.Access.Replace(ctx, access.Modules, nil); err != nil {
		t.Fatal(err)
	}
	f.s.groupLister = func(context.Context) ([]directory.Group, error) { return f.groups, nil }
	f.s.installedAccessModules = func(context.Context) ([]accessModule, error) {
		return []accessModule{{ID: "wiki", Name: "Wiki"}, {ID: "chat", Name: "Chat"}}, nil
	}
	f.s.restartChat = func(context.Context) error { f.restarts++; return nil }
	if _, err := f.s.DB.Exec(ctx, `INSERT INTO admin_users (email, password_hash) VALUES ('boss@example.com', 'x')`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.DB.Exec(ctx, `INSERT INTO sessions (token, admin_user_id, expires_at) SELECT 'admintoken', id, now() + interval '1 hour' FROM admin_users`); err != nil {
		t.Fatal(err)
	}
	f.admin = "admintoken"
	return f
}

func (f *adminFixture) call(method, path, admin, body string) (int, string) {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if admin != "" {
		r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: admin})
	}
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func (f *adminFixture) put(t *testing.T, off ...access.Off) int {
	t.Helper()
	if off == nil {
		off = []access.Off{}
	}
	b, _ := json.Marshal(map[string]any{"off": off})
	code, _ := f.call("PUT", "/api/access", f.admin, string(b))
	return code
}

func TestAccessAPIRequiresAdmin(t *testing.T) {
	f := newAdminFixture(t)
	for _, m := range []string{"GET", "PUT"} {
		body := ""
		if m == "PUT" {
			body = `{"off":[]}`
		}
		if code, _ := f.call(m, "/api/access", "", body); code != http.StatusUnauthorized {
			t.Errorf("%s: %d", m, code)
		}
	}
}

func TestAccessRoundTrip(t *testing.T) {
	f := newAdminFixture(t)
	want := []access.Off{{Group: "warehouse", Module: "wiki"}}
	if code := f.put(t, want...); code >= 300 {
		t.Fatal(code)
	}
	code, body := f.call("GET", "/api/access", f.admin, "")
	var got struct {
		Modules []accessModule `json:"modules"`
		Groups  []string       `json:"groups"`
		Off     []access.Off   `json:"off"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil || code != 200 {
		t.Fatal(code, body, err)
	}
	if !slices.Equal(got.Off, want) || !slices.Equal(got.Groups, []string{"office", "warehouse"}) || len(got.Modules) != 2 {
		t.Fatalf("%+v", got)
	}
}

func TestAccessRejectsUnknown(t *testing.T) {
	f := newAdminFixture(t)
	for name, off := range map[string]access.Off{
		"group": {Group: "nobody", Module: "wiki"}, "video": {Group: "office", Module: "video-jitsi"}, "not installed": {Group: "office", Module: "tasks"},
	} {
		if code := f.put(t, off); code != http.StatusBadRequest {
			t.Errorf("%s: %d", name, code)
		}
	}
	if rows, err := f.s.Access.List(t.Context()); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}

func TestRevokingChatRestartsOnlyOnNewDenial(t *testing.T) {
	f := newAdminFixture(t)
	step := func(want int, off ...access.Off) {
		t.Helper()
		if code := f.put(t, off...); code >= 300 {
			t.Fatal(code)
		}
		if f.restarts != want {
			t.Fatalf("restarts = %d, want %d", f.restarts, want)
		}
	}
	step(0, access.Off{Group: "warehouse", Module: "wiki"})
	step(1, access.Off{Group: "warehouse", Module: "chat"})
	step(1, access.Off{Group: "warehouse", Module: "chat"}) // unchanged
	step(1)                                                 // ticked again
}

func TestMembershipChangeRestartsChat(t *testing.T) {
	f := newAdminFixture(t)
	if f.put(t, access.Off{Group: "warehouse", Module: "chat"}) >= 300 {
		t.Fatal("setup")
	}
	before := f.restarts
	err := f.s.revokingChat(t.Context(), func() error {
		f.groups = []directory.Group{{Name: "warehouse", Members: []string{"dana", "sam"}}, {Name: "office"}}
		return nil
	})
	if err != nil || f.restarts != before+1 {
		t.Fatal(err, f.restarts)
	}
}

func TestNewUserIsRestrictedAtOnce(t *testing.T) {
	f := newAdminFixture(t)
	if f.put(t, access.Off{Group: "warehouse", Module: "chat"}) >= 300 {
		t.Fatal("setup")
	}
	const check = "/api/internal/access?module=chat&by=basic"
	as := "Basic bmV3Ong=" // new:x
	if got := f.do("GET", check, "", as); got != 204 {
		t.Fatal("before the user exists", got)
	}
	f.groups = append(f.groups, directory.Group{Name: "warehouse", Members: []string{"new"}})
	f.call("POST", "/api/users", f.admin, `{}`) // any change to users clears the cache
	if got := f.do("GET", check, "", as); got != 403 {
		t.Fatal(got)
	}
}
