package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"it-platform/ai/internal/dbx"
)

var officeServer = Hardware{MemoryGB: 15.4, Threads: 8, FreeDiskGB: 100, AVX2: true}

func TestRecommendation(t *testing.T) {
	none := func(Model) bool { return false }
	for _, c := range []struct {
		h    Hardware
		want string
	}{
		{Hardware{MemoryGB: 3.8, Threads: 4, FreeDiskGB: 50}, ""},
		{Hardware{MemoryGB: 7.1, Threads: 8, FreeDiskGB: 50}, "light"},
		{officeServer, "standard"},
		{Hardware{MemoryGB: 15.4, Threads: 4, FreeDiskGB: 50}, "light"},
		{Hardware{MemoryGB: 31.2, Threads: 16, FreeDiskGB: 50}, "better"},
		{Hardware{MemoryGB: 31.2, Threads: 16, FreeDiskGB: 3}, ""},
	} {
		if got := recommend(c.h, none); got != c.want {
			t.Errorf("%+v: recommended %q, want %q", c.h, got, c.want)
		}
	}
	light := Models[0]
	if unfit(light, Hardware{MemoryGB: 4}, false) != noMemory || unfit(light, Hardware{MemoryGB: 8, FreeDiskGB: 1}, false) != noDisk {
		t.Error("too little memory or disk must be said")
	}
	if unfit(light, Hardware{MemoryGB: 8, FreeDiskGB: 1}, true) != "" {
		t.Error("a downloaded model needs no more disk")
	}
}

func TestChunks(t *testing.T) {
	got := chunks("aaaa\nbbbb\ncccc\n", 10)
	if len(got) != 2 || got[0] != "aaaa\nbbbb\n" || got[1] != "cccc\n" {
		t.Errorf("got %q", got)
	}
	got = chunks(strings.Repeat("é", 25), 10)
	if len(got) != 3 || strings.Join(got, "") != strings.Repeat("é", 25) {
		t.Errorf("a long line is cut between characters: %q", got)
	}
}

// fixture is the service with stand-ins for the engine, the platform and the
// two modules. Employees: ann may use everything, ben has no wiki, cat has no
// assistant. Transcript 1 belongs to a conversation ann is in, 2 to nobody.
type fixture struct {
	t    *testing.T
	a    *App
	api  *httptest.Server
	mu   sync.Mutex
	sent []string // what the model was given
	have bool     // the engine has the model
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := t.Context()
	schema := fmt.Sprintf("a%d", time.Now().UnixNano())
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
		INSERT INTO employee_sessions SELECT u, u, now() + interval '1 hour' FROM unnest(ARRAY['ann','ben','cat']) u;
	`); err != nil {
		t.Fatal(err)
	}
	if err := dbx.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, have: true}
	serve := func(h http.HandlerFunc) string {
		s := httptest.NewServer(h)
		t.Cleanup(s.Close)
		return s.URL
	}
	who := func(r *http.Request, name string) string {
		if c, err := r.Cookie(name); err == nil {
			return c.Value
		}
		return ""
	}
	a := New(db)
	a.Hardware = func() Hardware { return officeServer }
	a.Engine = serve(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.URL.Path {
		case "/api/tags":
			if f.have {
				fmt.Fprint(w, `{"models":[{"name":"qwen3.5:2b"}]}`)
			} else {
				fmt.Fprint(w, `{"models":[]}`)
			}
		case "/api/chat":
			body, _ := io.ReadAll(r.Body)
			f.sent = append(f.sent, string(body))
			fmt.Fprint(w, `{"message":{"role":"assistant","content":" Three weeks. "}}`)
		}
	})
	a.Platform = serve(func(w http.ResponseWriter, r *http.Request) {
		user, module := who(r, employeeCookie), r.URL.Query().Get("module")
		if (user == "ben" && module == "wiki") || (user == "cat" && module == "ai-assistant") {
			w.WriteHeader(403)
			return
		}
		w.WriteHeader(204)
	})
	a.Wiki = serve(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Query().Get("q"), "parental") {
			fmt.Fprint(w, `{"passages":[]}`)
			return
		}
		fmt.Fprintf(w, `{"passages":[{"path":"hr/leave","title":"Leave","text":"SECRET for %s"}]}`, who(r, employeeCookie))
	})
	a.Transcripts = serve(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		asAdmin := strings.HasPrefix(r.URL.Path, "/api/transcripts/")
		lines := `[{"speaker":"Sara","text":"we move in March"}]`
		switch {
		case id == "1" && !asAdmin && who(r, employeeCookie) == "ann":
			fmt.Fprintf(w, `{"status":"done","kind":"group","lines":%s}`, lines)
		case id == "1" && asAdmin:
			fmt.Fprint(w, `{"status":"done","kind":"group"}`)
		case id == "2" && asAdmin:
			fmt.Fprintf(w, `{"status":"done","kind":"none","lines":%s}`, lines)
		default:
			w.WriteHeader(404)
		}
	})
	f.a = a
	f.api = httptest.NewServer(a.Handler())
	t.Cleanup(f.api.Close)
	return f
}

func (f *fixture) do(method, path, token, body string) (int, map[string]any) {
	f.t.Helper()
	req, _ := http.NewRequest(method, f.api.URL+path, strings.NewReader(body))
	cookie := employeeCookie
	if token == "admin" {
		cookie = adminCookie
	}
	if token != "" {
		req.AddCookie(&http.Cookie{Name: cookie, Value: token})
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	out := map[string]any{}
	json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func (f *fixture) choose() {
	f.t.Helper()
	if status, _ := f.do("PUT", "/api/ai/model", "admin", `{"model":"light"}`); status != 204 {
		f.t.Fatalf("choose: %d", status)
	}
}

func TestChoosingAModel(t *testing.T) {
	f := newFixture(t)
	if status, _ := f.do("PUT", "/api/ai/model", "ann", `{"model":"light"}`); status != 401 {
		t.Errorf("an employee can't choose: %d", status)
	}
	if status, _ := f.do("PUT", "/api/ai/model", "admin", `{"model":"better"}`); status != 409 {
		t.Errorf("a model too big for the server is refused: %d", status)
	}
	if status, _ := f.do("PUT", "/api/ai/model", "admin", `{"model":"llama"}`); status != 400 {
		t.Errorf("only listed models: %d", status)
	}
	_, s := f.do("GET", "/api/ai/status", "admin", "")
	if s["state"] != "none" || s["recommended"] != "standard" {
		t.Errorf("before choosing: %v", s)
	}
	f.choose()
	if _, s = f.do("GET", "/api/ai/status", "admin", ""); s["state"] != "ready" || s["chosen"] != "light" {
		t.Errorf("after choosing: %v", s)
	}
}

func TestAskFollowsAccess(t *testing.T) {
	f := newFixture(t)
	const q = `{"question":"How early do I ask for leave?"}`
	if status, out := f.do("POST", "/api/portal/ai/ask", "ann", q); status != 409 || out["detail"] != "not_ready" {
		t.Errorf("no model chosen: %d %v", status, out)
	}
	f.choose()
	if status, _ := f.do("POST", "/api/portal/ai/ask", "", q); status != 401 {
		t.Errorf("signed out: %d", status)
	}
	if status, _ := f.do("POST", "/api/portal/ai/ask", "cat", q); status != 403 {
		t.Errorf("assistant unticked for the group: %d", status)
	}
	if status, out := f.do("POST", "/api/portal/ai/ask", "ben", q); status != 409 || out["detail"] != "no_wiki" {
		t.Errorf("wiki unticked for the group: %d %v", status, out)
	}
	if len(f.sent) != 0 {
		t.Fatalf("nothing should have reached the model: %v", f.sent)
	}
	status, out := f.do("POST", "/api/portal/ai/ask", "ann", q)
	if status != 200 || out["answer"] != "Three weeks." || len(out["sources"].([]any)) != 1 {
		t.Fatalf("answer: %d %v", status, out)
	}
	// The wiki was asked as ann, and thinking mode is off.
	if !strings.Contains(f.sent[0], "SECRET for ann") || !strings.Contains(f.sent[0], `"think":false`) {
		t.Errorf("sent to the model: %s", f.sent[0])
	}
	status, out = f.do("POST", "/api/portal/ai/ask", "ann", `{"question":"parental?"}`)
	if status != 200 || out["answer"] != "" || len(f.sent) != 1 {
		t.Errorf("with no page the model isn't asked: %d %v", status, out)
	}
}

func TestSummaries(t *testing.T) {
	f := newFixture(t)
	f.choose()
	if status, _ := f.do("GET", "/api/portal/ai/summaries/1", "ben", ""); status != 404 {
		t.Errorf("not in the conversation: %d", status)
	}
	if status, _ := f.do("POST", "/api/ai/summaries/1", "admin", ""); status != 404 {
		t.Errorf("the admin doesn't read conversations' calls: %d", status)
	}
	if status, out := f.do("POST", "/api/portal/ai/summaries/1", "ann", ""); status != 200 || out["status"] != "queued" {
		t.Fatalf("request: %d %v", status, out)
	}
	if status, _ := f.do("PUT", "/api/portal/ai/summaries/1", "ann", `{"summary":"x"}`); status != 404 {
		t.Errorf("nothing to edit yet: %d", status)
	}
	if worked, err := f.a.ProcessNext(t.Context()); !worked || err != nil {
		t.Fatalf("process: %v %v", worked, err)
	}
	_, out := f.do("GET", "/api/portal/ai/summaries/1", "ann", "")
	if out["status"] != "done" || out["summary"] != "Three weeks." {
		t.Fatalf("done: %v", out)
	}
	var input string
	f.a.DB.QueryRow(t.Context(), `SELECT input FROM ai_summaries`).Scan(&input)
	if input != "" {
		t.Errorf("the copy of the text is emptied: %q", input)
	}
	if _, out := f.do("PUT", "/api/portal/ai/summaries/1", "ann", `{"summary":"Corrected"}`); out["summary"] != "Corrected" || out["edited_by"] != "ann" {
		t.Errorf("edit: %v", out)
	}
	if status, out := f.do("POST", "/api/ai/summaries/2", "admin", ""); status != 200 || out["status"] != "queued" {
		t.Errorf("admin, a call with no conversation: %d %v", status, out)
	}
}

func TestLongMeetingIsSummarisedInParts(t *testing.T) {
	f := newFixture(t)
	f.choose()
	text := strings.Repeat("Sara: we talked about the office move again.\n", 500)
	if _, err := f.a.summarise(t.Context(), "qwen3.5:2b", text); err != nil {
		t.Fatal(err)
	}
	if len(f.sent) != len(chunks(text, chunkChars))+1 {
		t.Errorf("one call per part and one to join them, got %d", len(f.sent))
	}
}

func TestPlainTakesTheFormattingMarksOut(t *testing.T) {
	got := plain("### Actions\n*   **Lina** - quotes\n  * 2 * 3 = 6 #1\n")
	if want := "Actions\n• Lina - quotes\n  • 2 * 3 = 6 #1"; got != want {
		t.Errorf("got %q", got)
	}
}
