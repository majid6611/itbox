package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"it-platform/tasks/internal/dbx"
)

type fixture struct {
	t    *testing.T
	a    *App
	api  *httptest.Server
	down bool // the directory fails while true
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := t.Context()
	schema := fmt.Sprintf("t%d", time.Now().UnixNano())
	admin, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		admin.Close(context.Background())
	})
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	// What the platform owns.
	if _, err := db.Exec(ctx, `
		CREATE TABLE admin_users (id serial primary key, email text);
		CREATE TABLE sessions (token text, admin_user_id int, expires_at timestamptz);
		CREATE TABLE employee_sessions (token text, username text, expires_at timestamptz);
		CREATE TABLE disabled_users (username text);
		CREATE FUNCTION itp_admin_email(t text) RETURNS SETOF text LANGUAGE sql SET search_path FROM CURRENT AS
			'SELECT a.email FROM sessions s JOIN admin_users a ON a.id = s.admin_user_id WHERE s.token = t AND s.expires_at > now()';
		CREATE FUNCTION itp_employee_username(t text) RETURNS SETOF text LANGUAGE sql SET search_path FROM CURRENT AS
			'SELECT lower(s.username) FROM employee_sessions s WHERE s.token = t AND s.expires_at > now() AND NOT EXISTS (SELECT FROM disabled_users d WHERE lower(d.username) = lower(s.username))';
		INSERT INTO admin_users (email) VALUES ('boss@example.test');
		INSERT INTO sessions VALUES ('admin', 1, now() + interval '1 hour');
		INSERT INTO employee_sessions SELECT u, u, now() + interval '1 hour' FROM unnest(ARRAY['ann','ben','cat','dan']) u;
	`); err != nil {
		t.Fatal(err)
	}
	if err := dbx.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t}
	f.a = &App{DB: db, People: func(context.Context) ([]string, error) {
		if f.down {
			return nil, errors.New("directory down")
		}
		return []string{"ann", "ben", "cat", "dan"}, nil
	}}
	f.api = httptest.NewServer(f.a.Handler())
	t.Cleanup(f.api.Close)
	return f
}

const boss = "boss"

// call sends a request as a user (or as boss, the platform admin).
func (f *fixture) call(user, method, path, body string) (int, map[string]any) {
	f.t.Helper()
	code, raw := f.raw(user, method, path, body)
	var out map[string]any
	if len(raw) > 0 && raw[0] == '[' {
		var list []any
		json.Unmarshal(raw, &list)
		return code, map[string]any{"list": list}
	}
	json.Unmarshal(raw, &out)
	return code, out
}

func (f *fixture) raw(user, method, path, body string) (int, []byte) {
	f.t.Helper()
	req, err := http.NewRequest(method, f.api.URL+path, strings.NewReader(body))
	if err != nil {
		f.t.Fatal(err)
	}
	if user == boss {
		req.Header.Set("Cookie", "itp_session=admin")
	} else {
		req.Header.Set("Cookie", "itp_employee_session="+user)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, raw
}

// must is a call that has to succeed.
func (f *fixture) must(user, method, path, body string) map[string]any {
	f.t.Helper()
	code, out := f.call(user, method, path, body)
	if code >= 300 {
		f.t.Fatalf("%s %s as %s: %d %v", method, path, user, code, out)
	}
	return out
}

func (f *fixture) want(code int, user, method, path, body string) map[string]any {
	f.t.Helper()
	got, out := f.call(user, method, path, body)
	if got != code {
		f.t.Fatalf("%s %s as %s: got %d %v, want %d", method, path, user, got, out, code)
	}
	return out
}

const base = "/api/portal/tasks"

func id(m map[string]any) int64 { return int64(m["id"].(float64)) }

func (f *fixture) board(owner string, others ...string) int64 {
	f.t.Helper()
	b := id(f.must(owner, "POST", base+"/boards", `{"name":"Office move"}`))
	for _, u := range others {
		f.must(owner, "PUT", fmt.Sprintf("%s/boards/%d/members/%s", base, b, u), `{"admin":false}`)
	}
	return b
}

func (f *fixture) columns(user string, board int64) []map[string]any {
	f.t.Helper()
	var out []map[string]any
	for _, c := range f.must(user, "GET", fmt.Sprintf("%s/boards/%d", base, board), "")["columns"].([]any) {
		out = append(out, c.(map[string]any))
	}
	return out
}

func TestCreatorIsAdminWithThreeColumns(t *testing.T) {
	f := newFixture(t)
	b := f.board("ann")
	got := f.must("ann", "GET", fmt.Sprintf("%s/boards/%d", base, b), "")
	if got["admin"] != true || got["name"] != "Office move" {
		t.Fatal(got)
	}
	var names []string
	for _, c := range f.columns("ann", b) {
		names = append(names, c["name"].(string))
	}
	if strings.Join(names, ",") != "To do,Doing,Done" {
		t.Fatal(names)
	}
	if list := f.must("ann", "GET", base+"/boards", "")["list"].([]any); len(list) != 1 {
		t.Fatal(list)
	}
	f.want(400, "ann", "POST", base+"/boards", `{"name":"  "}`)
	f.want(400, "ann", "POST", base+"/boards", `{"name":"`+strings.Repeat("x", 61)+`"}`)
}

func TestStrangerGets404(t *testing.T) {
	f := newFixture(t)
	p := fmt.Sprintf("%s/boards/%d", base, f.board("ann"))
	f.want(404, "ben", "GET", p, "")
	f.want(404, "ben", "PATCH", p, `{"name":"mine"}`)
	f.want(404, "ben", "DELETE", p, "")
	f.want(404, "ben", "PUT", p+"/members/ben", `{"admin":true}`)
	if list := f.must("ben", "GET", base+"/boards", "")["list"].([]any); len(list) != 0 {
		t.Fatal(list)
	}
	f.want(401, "nobody", "GET", base+"/boards", "")
}

func TestMemberCannotAdminister(t *testing.T) {
	f := newFixture(t)
	p := fmt.Sprintf("%s/boards/%d", base, f.board("ann", "ben"))
	f.want(403, "ben", "PATCH", p, `{"name":"mine"}`)
	f.want(403, "ben", "DELETE", p, "")
	f.want(403, "ben", "PUT", p+"/members/cat", `{"admin":false}`)
	f.want(403, "ben", "DELETE", p+"/members/ann", "")
	f.must("ann", "PATCH", p, `{"name":"Renamed"}`)
	f.must("ann", "DELETE", p, "")
	f.want(404, "ann", "GET", p, "")
}

func TestLastAdminCannotLeaveOrStepDown(t *testing.T) {
	f := newFixture(t)
	p := fmt.Sprintf("%s/boards/%d", base, f.board("ann", "ben"))
	f.want(409, "ann", "DELETE", p+"/members/ann", "")
	f.want(409, "ann", "PUT", p+"/members/ann", `{"admin":false}`)
	f.must("ann", "PUT", p+"/members/ben", `{"admin":true}`)
	f.must("ann", "DELETE", p+"/members/ann", "")
	f.want(404, "ann", "GET", p, "")
}

func TestOnlyDirectoryPeopleCanBeAdded(t *testing.T) {
	f := newFixture(t)
	p := fmt.Sprintf("%s/boards/%d", base, f.board("ann"))
	f.want(400, "ann", "PUT", p+"/members/zed", `{"admin":false}`)
	if _, err := f.a.DB.Exec(t.Context(), `INSERT INTO disabled_users VALUES ('dan')`); err != nil {
		t.Fatal(err)
	}
	f.want(400, "ann", "PUT", p+"/members/dan", `{"admin":false}`)
	people := f.must("ann", "GET", base+"/people", "")["list"].([]any)
	if fmt.Sprint(people) != "[ann ben cat]" {
		t.Fatal(people)
	}
}

func TestDirectoryDownStillServesBoards(t *testing.T) {
	f := newFixture(t)
	p := fmt.Sprintf("%s/boards/%d", base, f.board("ann"))
	f.down = true
	f.must("ann", "GET", p, "")
	f.want(503, "ann", "GET", base+"/people", "")
	f.want(503, "ann", "PUT", p+"/members/ben", `{"admin":false}`)
}
