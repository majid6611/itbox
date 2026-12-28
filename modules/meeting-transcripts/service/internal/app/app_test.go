package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"it-platform/transcripts/internal/dbx"
)

const room = "0123456789abcdef"

type fixture struct {
	t       *testing.T
	a       *App
	capture *httptest.Server
	api     *httptest.Server
	engine  *httptest.Server
	broken  bool // the engine fails while true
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
	// What the platform and the chat module own.
	if _, err := db.Exec(ctx, `
		CREATE TABLE admin_users (id serial primary key, email text);
		CREATE TABLE sessions (token text, admin_user_id int, expires_at timestamptz);
		CREATE TABLE employee_sessions (token text, username text, expires_at timestamptz);
		CREATE TABLE disabled_users (username text);
		CREATE FUNCTION itp_admin_email(t text) RETURNS SETOF text LANGUAGE sql SET search_path FROM CURRENT AS
			'SELECT a.email FROM sessions s JOIN admin_users a ON a.id = s.admin_user_id WHERE s.token = t AND s.expires_at > now()';
		CREATE FUNCTION itp_employee_username(t text) RETURNS SETOF text LANGUAGE sql SET search_path FROM CURRENT AS
			'SELECT lower(s.username) FROM employee_sessions s WHERE s.token = t AND s.expires_at > now() AND NOT EXISTS (SELECT FROM disabled_users d WHERE lower(d.username) = lower(s.username))';
		CREATE TABLE chat_messages (id bigserial primary key, sender_username text, group_name text,
			recipient_username text, custom_group_id bigint, content text, created_at timestamptz default now());
		CREATE TABLE chat_group_members (group_id bigint, username text);
		INSERT INTO admin_users (email) VALUES ('boss@example.test');
		INSERT INTO sessions VALUES ('admin', 1, now() + interval '1 hour');
		INSERT INTO employee_sessions SELECT u, u, now() + interval '1 hour' FROM unnest(ARRAY['ann','ben','cat']) u;
	`); err != nil {
		t.Fatal(err)
	}
	if err := dbx.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t}
	f.engine = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if f.broken {
			w.WriteHeader(500)
			return
		}
		// "Hears" the payload of the first packet.
		var first struct{ Payload string }
		json.Unmarshal([]byte(strings.SplitN(string(body), "\n", 2)[0]), &first)
		fmt.Fprintf(w, `{"segments":[{"start":1.5,"end":2,"text":"said %s"}]}`, first.Payload)
	}))
	f.a = &App{DB: db, Spool: t.TempDir(), Engine: f.engine.URL,
		Groups: func(_ context.Context, user string) ([]string, error) {
			return map[string][]string{"ann": {"payroll"}, "ben": {"sales", "payroll"}, "cat": {"sales"}}[user], nil
		},
		From: func(*http.Request, string) bool { return true },
	}
	f.capture = httptest.NewServer(f.a.CaptureHandler())
	f.api = httptest.NewServer(f.a.APIHandler())
	t.Cleanup(func() { f.capture.Close(); f.api.Close(); f.engine.Close() })
	return f
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.a.DB.Exec(f.t.Context(), sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) speaker(meeting, roomName, endpoint, name string) {
	f.t.Helper()
	body := fmt.Sprintf(`{"meeting_id":%q,"room":%q,"endpoint_id":%q,"name":%q}`, meeting, roomName, endpoint, name)
	res, err := http.Post(f.capture.URL+"/speaker", "application/json", strings.NewReader(body))
	if err != nil || res.StatusCode != 204 {
		f.t.Fatalf("speaker: %v %v", res.Status, err)
	}
}

// bridge sends what the video bridge would for one transcription.
func (f *fixture) bridge(meeting string, endpoints ...string) {
	f.t.Helper()
	ctx := f.t.Context()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(f.capture.URL, "http")+"/capture?sessionId="+meeting, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	send := func(s string) {
		if err := c.Write(ctx, websocket.MessageText, []byte(s)); err != nil {
			f.t.Fatal(err)
		}
	}
	for _, e := range endpoints {
		tag := e + "-123"
		send(fmt.Sprintf(`{"event":"start","start":{"tag":%q,"customParameters":{"endpointId":%q}}}`, tag, e))
		send(fmt.Sprintf(`{"event":"media","media":{"tag":%q,"timestamp":"960","payload":"by-%s"}}`, tag, e))
	}
	send(`{"event":"ping","id":7}`)
	_, pong, err := c.Read(ctx)
	if err != nil || !strings.Contains(string(pong), `"pong"`) {
		f.t.Fatalf("ping answered with %s %v", pong, err)
	}
	c.Close(websocket.StatusNormalClosure, "")
	f.waitFor(`SELECT NOT EXISTS (SELECT FROM transcripts WHERE meeting_id = $1 AND status = 'recording')`, meeting)
}

func (f *fixture) waitFor(sql string, args ...any) {
	f.t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		var ok bool
		if err := f.a.DB.QueryRow(f.t.Context(), sql, args...).Scan(&ok); err == nil && ok {
			return
		}
	}
	f.t.Fatalf("never true: %s", sql)
}

func (f *fixture) work() {
	f.t.Helper()
	if _, err := f.a.ProcessNext(f.t.Context()); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) get(path, cookie string) (int, map[string]any) {
	f.t.Helper()
	return f.do("GET", path, cookie)
}

func (f *fixture) do(method, path, cookie string) (int, map[string]any) {
	f.t.Helper()
	req, _ := http.NewRequest(method, f.api.URL+path, nil)
	req.Header.Set("Cookie", cookie)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func emp(user string) string { return "itp_employee_session=" + user }

const boss = "itp_session=admin"

func (f *fixture) spooled() int {
	files, _ := filepath.Glob(filepath.Join(f.a.Spool, "*", "*"))
	return len(files)
}

func TestChannelCall(t *testing.T) {
	f := newFixture(t)
	f.exec(`INSERT INTO chat_messages (sender_username, group_name, content) VALUES ('ann', 'payroll', $1)`, "https://video.example/"+room)
	// Someone pasting the link elsewhere later must not move the transcript.
	f.exec(`INSERT INTO chat_messages (sender_username, group_name, content) VALUES ('cat', 'sales', $1)`, "https://video.example/"+room)
	f.speaker("m1", room, "aaaa", "Ann")
	f.speaker("m1", room, "bbbb", "Ben")
	f.bridge("m1", "aaaa", "bbbb")
	if f.spooled() != 2 {
		t.Fatalf("audio files: %d", f.spooled())
	}
	f.work()
	if f.spooled() != 0 {
		t.Fatal("audio kept after the text was made")
	}

	code, list := f.get("/api/portal/transcripts/list", emp("ann"))
	items, _ := list["transcripts"].([]any)
	if code != 200 || len(items) != 1 {
		t.Fatalf("list: %d %v", code, list)
	}
	id := int(items[0].(map[string]any)["id"].(float64))
	path := fmt.Sprintf("/api/portal/transcripts/%d", id)

	code, got := f.get(path, emp("ben"))
	lines, _ := got["lines"].([]any)
	if code != 200 || len(lines) != 2 || got["status"] != "done" || got["conversation"] != "payroll" {
		t.Fatalf("transcript: %d %v", code, got)
	}
	said := map[string]string{}
	for _, l := range lines {
		said[l.(map[string]any)["speaker"].(string)] = l.(map[string]any)["text"].(string)
	}
	if said["Ann"] != "said by-aaaa" || said["Ben"] != "said by-bbbb" {
		t.Fatalf("who said what: %v", said)
	}

	// Outsiders: not listed, and indistinguishable from "no such transcript".
	if code, list := f.get("/api/portal/transcripts/list", emp("cat")); code != 200 || len(list["transcripts"].([]any)) != 0 {
		t.Fatalf("outsider list: %d %v", code, list)
	}
	if code, _ := f.get(path, emp("cat")); code != 404 {
		t.Fatalf("outsider read: %d", code)
	}
	if code, _ := f.get(path, ""); code != 401 {
		t.Fatalf("signed out: %d", code)
	}
	// The admin sees that it exists but not what was said, and can delete it.
	admin := fmt.Sprintf("/api/transcripts/%d", id)
	if code, got := f.get(admin, boss); code != 200 || got["lines"] != nil {
		t.Fatalf("admin read of a group's call: %d %v", code, got)
	}
	if code, _ := f.do("DELETE", admin, emp("ann")); code != 401 {
		t.Fatalf("employee delete: %d", code)
	}
	if code, _ := f.do("DELETE", admin, boss); code != 204 {
		t.Fatalf("admin delete: %d", code)
	}
	if code, _ := f.get(path, emp("ann")); code != 404 {
		t.Fatalf("after delete: %d", code)
	}

	// Chat was told, in the conversation the call started in.
	var group, content string
	if err := f.a.DB.QueryRow(t.Context(), `SELECT group_name, content FROM chat_messages ORDER BY id DESC LIMIT 1`).Scan(&group, &content); err != nil {
		t.Fatal(err)
	}
	if group != "payroll" || content != fmt.Sprintf("/portal/transcripts/%d", id) {
		t.Fatalf("chat post: %s %s", group, content)
	}
}

func TestPrivateGroupAndDirectCalls(t *testing.T) {
	f := newFixture(t)
	f.exec(`INSERT INTO chat_group_members VALUES (5, 'ann'), (5, 'cat')`)
	f.exec(`INSERT INTO chat_messages (sender_username, custom_group_id, content) VALUES ('ann', 5, $1)`, "https://v.example/aaaaaaaaaaaaaaaa")
	f.exec(`INSERT INTO chat_messages (sender_username, recipient_username, content) VALUES ('ben', 'cat', $1)`, "https://v.example/bbbbbbbbbbbbbbbb")
	for meeting, r := range map[string]string{"m1": "aaaaaaaaaaaaaaaa", "m2": "bbbbbbbbbbbbbbbb"} {
		f.speaker(meeting, r, "aaaa", "X")
		f.bridge(meeting, "aaaa")
		f.work()
	}
	for user, want := range map[string]int{"ann": 1, "ben": 1, "cat": 2} {
		_, list := f.get("/api/portal/transcripts/list", emp(user))
		if got := len(list["transcripts"].([]any)); got != want {
			t.Errorf("%s sees %d, want %d", user, got, want)
		}
	}
}

// A call that didn't start in chat belongs to nobody: admin only.
func TestCallOutsideChat(t *testing.T) {
	f := newFixture(t)
	f.exec(`INSERT INTO chat_messages (sender_username, group_name, content) VALUES ('ann', 'payroll', 'https://v.example/standup')`)
	f.speaker("m1", "standup", "aaaa", "Ann")
	f.bridge("m1", "aaaa")
	f.work()
	_, list := f.get("/api/transcripts/list", boss)
	id := int(list["transcripts"].([]any)[0].(map[string]any)["id"].(float64))
	if code, got := f.get(fmt.Sprintf("/api/transcripts/%d", id), boss); code != 200 || len(got["lines"].([]any)) != 1 {
		t.Fatalf("admin: %d %v", code, got)
	}
	if _, list := f.get("/api/portal/transcripts/list", emp("ann")); len(list["transcripts"].([]any)) != 0 {
		t.Fatal("an employee can see it")
	}
	if code, _ := f.get("/api/transcripts/list", emp("ann")); code != 401 {
		t.Fatalf("employee on the admin list: %d", code)
	}
}

func TestFailureKeepsTheAudioAndRetries(t *testing.T) {
	f := newFixture(t)
	f.broken = true
	f.speaker("m1", room, "aaaa", "Ann")
	f.bridge("m1", "aaaa")
	for range 3 {
		f.exec(`UPDATE transcripts SET not_before = now()`)
		f.work()
	}
	f.waitFor(`SELECT status = 'error' AND attempts = 3 FROM transcripts`)
	if f.spooled() != 1 {
		t.Fatal("audio lost")
	}
	// Kept a week, then dropped.
	f.a.Tidy(t.Context())
	if f.spooled() != 1 {
		t.Fatal("dropped too soon")
	}
	f.exec(`UPDATE transcripts SET ended_at = now() - interval '8 days'`)
	f.a.Tidy(t.Context())
	if f.spooled() != 0 {
		t.Fatal("old audio kept")
	}
}

func TestInterruptedWorkIsPickedUpAgain(t *testing.T) {
	f := newFixture(t)
	f.speaker("m1", room, "aaaa", "Ann")
	f.bridge("m1", "aaaa")
	f.exec(`UPDATE transcripts SET status = 'transcribing'`)
	f.a.Recover(t.Context())
	f.work()
	f.waitFor(`SELECT status = 'done' FROM transcripts`)
}

func TestConnectionWithoutAudioLeavesNothing(t *testing.T) {
	f := newFixture(t)
	f.bridge("m1")
	f.waitFor(`SELECT NOT EXISTS (SELECT FROM transcripts)`)
}

func TestOnlyTheCallServersMaySendAudioOrNames(t *testing.T) {
	f := newFixture(t)
	f.a.From = func(_ *http.Request, host string) bool { return false }
	res, err := http.Post(f.capture.URL+"/speaker", "application/json", strings.NewReader(`{}`))
	if err != nil || res.StatusCode != 403 {
		t.Fatalf("speaker: %v %v", res.Status, err)
	}
	if _, res, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(f.capture.URL, "http")+"/capture?sessionId=m1", nil); err == nil || res.StatusCode != 403 {
		t.Fatalf("capture accepted: %v", err)
	}
}

func TestMeetingIDCannotLeaveTheSpoolFolder(t *testing.T) {
	f := newFixture(t)
	for _, bad := range []string{"", "..", "a/b", "..%2Fx"} {
		_, res, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(f.capture.URL, "http")+"/capture?sessionId="+bad, nil)
		if err == nil || res.StatusCode != 400 {
			t.Errorf("%q accepted", bad)
		}
	}
}
