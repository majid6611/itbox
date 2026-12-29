//go:build ldapfixture

package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"it-platform/backend/internal/audit"
	"it-platform/backend/internal/auth"
	"it-platform/backend/internal/db"
	"it-platform/backend/internal/employee"
	"it-platform/backend/internal/modules"
	"it-platform/backend/internal/proxy"
	"it-platform/backend/internal/testdb"
)

// Run only in the isolated environment created by scripts/test-ldap.sh.
func TestFixtureLDAP(t *testing.T) {
	ctx, pool := t.Context(), testdb.New(t)
	if err := db.Migrate(ctx, pool, "", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	reg, err := modules.NewRegistry(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m, err := modules.NewManager(ctx, reg, nil, proxy.NewManager(nil, t.TempDir(), "fixture"), pool, t.TempDir(), "localhost", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO admin_users(email,password_hash) VALUES ('boss@example.test','fixture');
 INSERT INTO sessions(token,admin_user_id,expires_at) SELECT 'admin',id,now()+interval '1 hour' FROM admin_users;
 INSERT INTO installed_modules(module_id,status,config) VALUES ('ldap-openldap','running','{"base_dn":"dc=fixture,dc=test","admin_password":"disposable-admin-2026"}')`); err != nil {
		t.Fatal(err)
	}
	s := &Server{DB: pool, Modules: m, Registry: reg, Auth: auth.NewService(pool), Employee: employee.NewService(pool), Audit: audit.NewService(pool)}
	r := NewRouter(s)
	call := func(method, path, data, cookie string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/api/"+path, strings.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Cookie", cookie)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: expected %d, got %d", method, path, want, w.Code)
		}
		return w
	}
	const admin = "itp_session=admin"
	for _, group := range []string{"sales", "hr"} {
		call("POST", "groups", `{"name":"`+group+`"}`, admin, 200)
	}
	call("POST", "users", `{"username":"alice","name":"Alice","email":"alice@fixture.test","groups":["sales"],"password":"initial-fixture"}`, admin, 200)
	login := func(password string) string {
		w := call("POST", "portal/login", `{"username":"Alice","password":"`+password+`"}`, "", 200)
		return strings.SplitN(w.Header().Get("Set-Cookie"), ";", 2)[0]
	}
	first := login("initial-fixture")
	// The directory image locks an account after 3 wrong passwords and never
	// forgets a failed one; the platform replaces that rule with its own.
	if err := s.ensureLockoutPolicy(ctx); err != nil {
		t.Fatal(err)
	}
	wrong := func(n int) {
		for range n {
			call("POST", "portal/login", `{"username":"alice","password":"wrong-fixture"}`, "", 401)
		}
		s.employeeLoginLimiter.Reset(rateLimitKey("")) // the per-address limit is a separate rule
	}
	wrong(9)
	login("initial-fixture")
	wrong(10)
	call("POST", "portal/login", `{"username":"alice","password":"initial-fixture"}`, "", 401)
	call("POST", "users/alice/reset-password", `{"password":"initial-fixture"}`, admin, 200)
	first = login("initial-fixture")
	group := func(name string) {
		if w := call("GET", "portal/me", "", first, 200); !strings.Contains(w.Body.String(), name) {
			t.Fatal(w.Body)
		}
	}
	group("sales")
	call("POST", "users/alice/groups", `{"groups":["sales","absent"]}`, admin, 400)
	call("POST", "users/alice/groups", `{"groups":[]}`, admin, 400)
	group("sales")
	call("POST", "users/alice/groups", `{"groups":["sales","hr"]}`, admin, 200)
	group(`"groups":["hr","sales"]`)
	call("POST", "users/alice/groups", `{"groups":["hr"]}`, admin, 200)
	group(`"groups":["hr"]`)
	call("POST", "users/alice/reset-password", `{"password":"new-fixture"}`, admin, 200)
	call("GET", "portal/me", "", first, 401)
	second := login("new-fixture")
	call("POST", "users/alice/disable", "{}", admin, 200)
	call("GET", "portal/me", "", second, 401)
	call("POST", "users/alice/reset-password", `{"password":"ignored-fixture"}`, admin, 400)
	w := call("POST", "users/alice/enable", "{}", admin, 200)
	var out struct{ Password string }
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	third := login(out.Password)
	call("GET", "portal/me", "", second, 401)
	call("DELETE", "users/alice", "", admin, 200)
	call("GET", "portal/me", "", third, 401)
}
