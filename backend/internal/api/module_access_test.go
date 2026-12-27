package api

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"it-platform/backend/internal/access"
	"it-platform/backend/internal/audit"
	"it-platform/backend/internal/auth"
	"it-platform/backend/internal/db"
	"it-platform/backend/internal/directory"
	"it-platform/backend/internal/employee"
	"it-platform/backend/internal/testdb"
)

type accessFixture struct {
	s      *Server
	router http.Handler
	groups []directory.Group
	token  map[string]string // employee session per username
}

type anyPassword struct{}

func (anyPassword) VerifyPassword(string, string) (bool, error) { return true, nil }

// newAccessFixture: dana is only in "warehouse", which has nothing ticked;
// sam is only in "office", which has everything.
func newAccessFixture(t *testing.T) *accessFixture {
	t.Helper()
	ctx, pool := t.Context(), testdb.New(t)
	if err := db.Migrate(ctx, pool, "", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	f := &accessFixture{token: map[string]string{}, groups: []directory.Group{
		{Name: "warehouse", Members: []string{"dana"}},
		{Name: "office", Members: []string{"sam"}},
	}}
	f.s = &Server{DB: pool, Auth: auth.NewService(pool), Employee: employee.NewService(pool), Audit: audit.NewService(pool)}
	f.s.Access = access.New(pool, func(context.Context) ([]directory.Group, error) { return f.groups, nil })
	var off []access.Off
	for _, m := range access.Modules {
		off = append(off, access.Off{Group: "warehouse", Module: m})
	}
	if err := f.s.Access.Replace(ctx, access.Modules, off); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"dana", "sam"} {
		token, err := f.s.Employee.Login(ctx, anyPassword{}, u, "x")
		if err != nil {
			t.Fatal(err)
		}
		f.token[u] = token
	}
	f.router = NewRouter(f.s)
	return f
}

func (f *accessFixture) do(method, path, token, authorization string) int {
	r := httptest.NewRequest(method, path, nil)
	if token != "" {
		r.AddCookie(&http.Cookie{Name: "itp_employee_session", Value: token})
	}
	if authorization != "" {
		r.Header.Set("Authorization", authorization)
	}
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, r)
	return w.Code
}

func TestPortalRoutesRefused(t *testing.T) {
	f := newAccessFixture(t)
	for _, c := range [][2]string{
		{"GET", "/api/portal/files"},
		{"PUT", "/api/portal/files/upload"},
		{"POST", "/api/portal/office/new"},
		{"GET", "/api/portal/calendar/events"},
		{"GET", "/api/portal/contacts"},
	} {
		if got := f.do(c[0], c[1], f.token["dana"], ""); got != http.StatusForbidden {
			t.Errorf("%s %s: %d", c[0], c[1], got)
		}
	}
}

func TestLookalikePathNotMatched(t *testing.T) {
	f := newAccessFixture(t)
	if got := f.do("GET", "/api/portal/filesystem", f.token["dana"], ""); got != http.StatusNotFound {
		t.Fatal(got)
	}
}

func TestAccessCheckSession(t *testing.T) {
	f := newAccessFixture(t)
	const url = "/api/internal/access?module=chat&by=session"
	for name, c := range map[string]struct {
		token string
		want  int
	}{"denied": {f.token["dana"], 403}, "allowed": {f.token["sam"], 204}, "no cookie": {"", 204}, "bad session": {"nope", 204}} {
		if got := f.do("GET", url, c.token, ""); got != c.want {
			t.Errorf("%s: %d", name, got)
		}
	}
}

func TestAccessCheckBasic(t *testing.T) {
	f := newAccessFixture(t)
	const url = "/api/internal/access?module=calendar-radicale&by=basic"
	basic := func(s string) string { return "Basic " + base64.StdEncoding.EncodeToString([]byte(s)) }
	for header, want := range map[string]int{
		basic("dana:x"): 403, basic("DANA:x"): 403, basic("sam:x"): 204,
		"": 204, "Basic !!!": 403, "Bearer t": 204,
	} {
		if got := f.do("GET", url, "", header); got != want {
			t.Errorf("%q: %d, want %d", header, got, want)
		}
	}
}

func TestAccessCheckRefusesWhenItCannotTell(t *testing.T) {
	f := newAccessFixture(t)
	f.s.Access = access.New(f.s.DB, func(context.Context) ([]directory.Group, error) { return nil, errors.New("down") })
	if got := f.do("GET", "/api/internal/access?module=chat&by=session", f.token["sam"], ""); got != 403 {
		t.Fatal(got)
	}
}

func TestPortalModulesHidesDenied(t *testing.T) {
	body := portalModulesBody{
		Modules:                map[string]bool{"chat": true, "wiki": true, "voip": true},
		VideoCallBaseURL:       "https://video.test",
		CalendarAvailable:      true,
		CalendarCalDAVBaseURL:  "http://cal.test",
		ContactsAvailable:      true,
		ContactsCardDAVBaseURL: "http://card.test",
		FileShareHostname:      "files.test",
	}
	hideDenied(&body, []string{"fileshare-webdav", "calendar-radicale", "contacts-radicale", "chat"})
	if body.Modules["chat"] || !body.Modules["wiki"] || !body.Modules["voip"] {
		t.Fatal(body.Modules)
	}
	if body.CalendarAvailable || body.CalendarCalDAVBaseURL != "" || body.ContactsAvailable ||
		body.ContactsCardDAVBaseURL != "" || body.FileShareHostname != "" || body.VideoCallBaseURL == "" {
		t.Fatalf("%+v", body)
	}
	if !slices.Contains(body.Denied, "chat") {
		t.Fatal(body.Denied)
	}
}
