package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"it-platform/support/internal/store"
)

type env struct {
	t   *testing.T
	srv *Server
	h   http.Handler
	now time.Time
}

func newEnv(t *testing.T) *env {
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	e := &env{t: t, now: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)}
	e.srv = newServer(st, "correct horse battery", func() time.Time { return e.now })
	e.h = e.srv.routes()
	return e
}

func (e *env) do(method, path, body string, hdr map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	return w
}

func (e *env) login() *http.Cookie {
	w := e.do("POST", "/admin/api/login", `{"password":"correct horse battery"}`, map[string]string{"X-Requested-With": "support"})
	if w.Code != 200 {
		e.t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	return w.Result().Cookies()[0]
}

func (e *env) newKey(customer string) string {
	c := e.login()
	w := e.do("POST", "/admin/api/licences", `{"customer":"`+customer+`"}`, map[string]string{"X-Requested-With": "support"}, c)
	var out struct{ Key string }
	json.Unmarshal(w.Body.Bytes(), &out)
	if !strings.HasPrefix(out.Key, "ITB-") {
		e.t.Fatalf("no key: %s", w.Body)
	}
	return out.Key
}

const installID = "11111111-2222-3333-4444-555555555555"

func reportBody(logs string) string {
	return `{"install_id":"` + installID + `","platform_version":"1.2.3","machine":{"cpu_pct":5,"mem_pct":40,"disk_pct":50,"disk_free_gb":9,"load1":0.1,"uptime_secs":7200},
"checks":[{"name":"Disk space","status":"ok","detail":"fine"}],"modules":[{"id":"wiki","version":"1.0.7","status":"running"}],"logs":` + logs + `}`
}

func TestReportNeedsValidKey(t *testing.T) {
	e := newEnv(t)
	for _, auth := range []string{"", "Bearer nope", "Bearer "} {
		w := e.do("POST", "/api/report", reportBody("[]"), map[string]string{"Authorization": auth})
		if w.Code != 401 {
			t.Errorf("auth %q: got %d", auth, w.Code)
		}
	}
}

func TestReportStoresAndDedupesLogs(t *testing.T) {
	e := newEnv(t)
	key := e.newKey("Acme")
	logs := `[{"id":7,"at":"2026-12-15T11:00:00Z","level":"error","source":"wiki","message":"db timeout"},{"id":8,"at":"2026-12-15T11:01:00Z","level":"warn","source":"chat","message":"slow"}]`
	for i := 0; i < 2; i++ { // the same lines sent twice must not duplicate
		e.now = e.now.Add(5 * time.Minute)
		if w := e.do("POST", "/api/report", reportBody(logs), map[string]string{"Authorization": "Bearer " + key}); w.Code != 200 {
			t.Fatalf("report: %d %s", w.Code, w.Body)
		}
	}
	c := e.login()
	w := e.do("GET", "/admin/api/installs/"+installID+"/logs?q=TIMEOUT", "", nil, c)
	var got []store.LogLine
	json.Unmarshal(w.Body.Bytes(), &got)
	if len(got) != 1 || got[0].Source != "wiki" {
		t.Fatalf("search: %+v", got)
	}
	w = e.do("GET", "/admin/api/installs/"+installID+"/logs", "", nil, c)
	json.Unmarshal(w.Body.Bytes(), &got)
	if len(got) != 2 {
		t.Fatalf("want 2 lines, got %d", len(got))
	}
	w = e.do("GET", "/admin/api/installs/"+installID+"/logs?level=error", "", nil, c)
	json.Unmarshal(w.Body.Bytes(), &got)
	if len(got) != 1 || got[0].Level != "error" {
		t.Fatalf("errors only: %+v", got)
	}
}

func TestRevokedLicenceIsRejected(t *testing.T) {
	e := newEnv(t)
	key := e.newKey("Acme")
	c := e.login()
	if w := e.do("POST", "/admin/api/licences/1/revoke", "", map[string]string{"X-Requested-With": "support"}, c); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if w := e.do("GET", "/api/licence", "", map[string]string{"Authorization": "Bearer " + key}); w.Code != 401 {
		t.Fatalf("revoked key accepted: %d", w.Code)
	}
}

func installStatus(t *testing.T, e *env) (status, reason string) {
	c := e.login()
	w := e.do("GET", "/admin/api/installs", "", nil, c)
	var list []struct{ Status, Reason string }
	json.Unmarshal(w.Body.Bytes(), &list)
	if len(list) != 1 {
		t.Fatalf("list: %s", w.Body)
	}
	return list[0].Status, list[0].Reason
}

func TestStatusOkBadOffline(t *testing.T) {
	e := newEnv(t)
	key := e.newKey("Acme")
	auth := map[string]string{"Authorization": "Bearer " + key}
	e.do("POST", "/api/report", reportBody("[]"), auth)
	if s, _ := installStatus(t, e); s != "ok" {
		t.Fatalf("want ok, got %s", s)
	}
	bad := strings.Replace(reportBody("[]"), `"status":"ok"`, `"status":"bad"`, 1)
	e.now = e.now.Add(5 * time.Minute)
	e.do("POST", "/api/report", bad, auth)
	if s, r := installStatus(t, e); s != "bad" || !strings.Contains(r, "Disk space") {
		t.Fatalf("want bad, got %s %q", s, r)
	}
	e.now = e.now.Add(time.Hour)
	if s, _ := installStatus(t, e); s != "offline" {
		t.Fatalf("want offline after an hour of silence, got %s", s)
	}
}

func TestSupportFileRoundTrip(t *testing.T) {
	e := newEnv(t)
	key := e.newKey("Acme")
	hdr := map[string]string{"Authorization": "Bearer " + key, "X-Install-Id": installID}
	if w := e.do("POST", "/api/support-file", "hello diagnostics", hdr); w.Code != 200 {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	if w := e.do("POST", "/api/support-file", "", hdr); w.Code == 200 {
		t.Fatal("empty file accepted")
	}
	if w := e.do("POST", "/api/support-file", "x", map[string]string{"Authorization": "Bearer " + key}); w.Code != 400 {
		t.Fatalf("missing install id: %d", w.Code)
	}
	c := e.login()
	w := e.do("GET", "/admin/api/files/1", "", nil, c)
	b, _ := io.ReadAll(w.Body)
	if string(b) != "hello diagnostics" || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("download: %q %s", b, w.Header().Get("Content-Type"))
	}
}

func TestSupportFileKeepsOnlyNewest(t *testing.T) {
	e := newEnv(t)
	key := e.newKey("Acme")
	hdr := map[string]string{"Authorization": "Bearer " + key, "X-Install-Id": installID}
	for i := 0; i < store.FilesPerInst+5; i++ {
		e.now = e.now.Add(2 * time.Minute)
		e.do("POST", "/api/support-file", "f", hdr)
	}
	c := e.login()
	w := e.do("GET", "/admin/api/installs/"+installID, "", nil, c)
	var d struct{ Files []any }
	json.Unmarshal(w.Body.Bytes(), &d)
	if len(d.Files) != store.FilesPerInst {
		t.Fatalf("kept %d", len(d.Files))
	}
}

func TestAdminNeedsSession(t *testing.T) {
	e := newEnv(t)
	for _, p := range []string{"/admin/api/installs", "/admin/api/licences", "/admin/api/files/1", "/admin/api/installs/x/logs"} {
		if w := e.do("GET", p, "", nil); w.Code != 401 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	forged := &http.Cookie{Name: cookieName, Value: "99999999999.deadbeef"}
	if w := e.do("GET", "/admin/api/installs", "", nil, forged); w.Code != 401 {
		t.Errorf("forged cookie: %d", w.Code)
	}
	// the licence key is not an admin credential
	key := e.newKey("Acme")
	if w := e.do("GET", "/admin/api/installs", "", map[string]string{"Authorization": "Bearer " + key}); w.Code != 401 {
		t.Errorf("licence key opened admin: %d", w.Code)
	}
}

func TestSessionExpiresAndPostsNeedHeader(t *testing.T) {
	e := newEnv(t)
	c := e.login()
	if w := e.do("POST", "/admin/api/licences", `{"customer":"x"}`, nil, c); w.Code != 403 {
		t.Errorf("post without header: %d", w.Code)
	}
	e.now = e.now.Add(sessionTTL + time.Minute)
	if w := e.do("GET", "/admin/api/installs", "", nil, c); w.Code != 401 {
		t.Errorf("expired session: %d", w.Code)
	}
}

func TestLoginBrake(t *testing.T) {
	e := newEnv(t)
	h := map[string]string{"X-Requested-With": "support"}
	for i := 0; i < 5; i++ {
		if w := e.do("POST", "/admin/api/login", `{"password":"wrong"}`, h); w.Code != 401 {
			t.Fatalf("attempt %d: %d", i, w.Code)
		}
	}
	if w := e.do("POST", "/admin/api/login", `{"password":"correct horse battery"}`, h); w.Code != 429 {
		t.Fatalf("expected brake, got %d", w.Code)
	}
	e.now = e.now.Add(61 * time.Second)
	if w := e.do("POST", "/admin/api/login", `{"password":"correct horse battery"}`, h); w.Code != 200 {
		t.Fatalf("after a minute: %d", w.Code)
	}
}

func TestBadReports(t *testing.T) {
	e := newEnv(t)
	key := e.newKey("Acme")
	auth := map[string]string{"Authorization": "Bearer " + key}
	for _, body := range []string{`{}`, `not json`, `{"install_id":"../../etc"}`} {
		if w := e.do("POST", "/api/report", body, auth); w.Code != 400 {
			t.Errorf("%q: %d", body, w.Code)
		}
	}
}

func TestHistoryKeepsEachReport(t *testing.T) {
	e := newEnv(t)
	key := e.newKey("Acme")
	auth := map[string]string{"Authorization": "Bearer " + key}
	for i, cpu := range []string{"10", "20", "30"} {
		e.now = e.now.Add(5 * time.Minute)
		body := strings.Replace(reportBody("[]"), `"cpu_pct":5`, `"cpu_pct":`+cpu, 1)
		if w := e.do("POST", "/api/report", body, auth); w.Code != 200 {
			t.Fatalf("report %d: %d", i, w.Code)
		}
	}
	c := e.login()
	var h []store.Sample
	w := e.do("GET", "/admin/api/installs/"+installID+"/history?hours=1", "", nil, c)
	json.Unmarshal(w.Body.Bytes(), &h)
	if len(h) != 3 || h[0].CPU != 10 || h[2].CPU != 30 || h[2].Mem != 40 || h[2].Disk != 50 {
		t.Fatalf("history: %+v", h)
	}
	// samples older than the window are left out
	e.now = e.now.Add(3 * time.Hour)
	w = e.do("GET", "/admin/api/installs/"+installID+"/history?hours=1", "", nil, e.login())
	json.Unmarshal(w.Body.Bytes(), &h)
	if len(h) != 0 {
		t.Fatalf("old samples returned: %+v", h)
	}
	// the list carries the latest machine numbers for the fleet view
	w = e.do("GET", "/admin/api/installs", "", nil, e.login())
	var list []struct {
		Machine struct {
			CPU float64 `json:"cpu_pct"`
		}
	}
	json.Unmarshal(w.Body.Bytes(), &list)
	if len(list) != 1 || list[0].Machine.CPU != 30 {
		t.Fatalf("list machine: %s", w.Body)
	}
}

func TestPruneDropsOldSamples(t *testing.T) {
	e := newEnv(t)
	key := e.newKey("Acme")
	e.do("POST", "/api/report", reportBody("[]"), map[string]string{"Authorization": "Bearer " + key})
	if err := e.srv.st.Prune(e.now.AddDate(0, 0, store.SampleKeepDays+1)); err != nil {
		t.Fatal(err)
	}
	h, _ := e.srv.st.History(installID, 24*30, e.now.AddDate(0, 0, 1))
	if len(h) != 0 {
		t.Fatalf("kept %d", len(h))
	}
}

func TestReportsAreRateLimitedPerInstall(t *testing.T) {
	e := newEnv(t)
	key := e.newKey("Acme")
	auth := map[string]string{"Authorization": "Bearer " + key}
	if w := e.do("POST", "/api/report", reportBody(`[{"id":1,"at":"2026-12-15T11:00:00Z","level":"error","source":"a","message":"first"}]`), auth); w.Code != 200 {
		t.Fatalf("first: %d", w.Code)
	}
	// every minute is too often: refused, told how long to wait, nothing stored
	e.now = e.now.Add(time.Minute)
	w := e.do("POST", "/api/report", reportBody(`[{"id":2,"at":"2026-12-15T11:01:00Z","level":"error","source":"a","message":"second"}]`), auth)
	if w.Code != 429 {
		t.Fatalf("one minute later: want 429, got %d", w.Code)
	}
	if ra, _ := strconv.Atoi(w.Header().Get("Retry-After")); ra < 170 || ra > 181 {
		t.Fatalf("Retry-After %q, want about 3 minutes", w.Header().Get("Retry-After"))
	}
	var logs []store.LogLine
	json.Unmarshal(e.do("GET", "/admin/api/installs/"+installID+"/logs", "", nil, e.login()).Body.Bytes(), &logs)
	if len(logs) != 1 || logs[0].Message != "first" {
		t.Fatalf("a refused report must store nothing: %+v", logs)
	}
	// hammering does not extend the wait: it counts from the last accepted report
	e.now = e.now.Add(3 * time.Minute)
	if w := e.do("POST", "/api/report", reportBody("[]"), auth); w.Code != 200 {
		t.Fatalf("after the gap: %d", w.Code)
	}
}

const otherInstall = "99999999-2222-3333-4444-555555555555"

func reportFor(id string) string { return strings.Replace(reportBody("[]"), installID, id, 1) }

func TestSecondLiveInstallIsRefused(t *testing.T) {
	e := newEnv(t)
	key := e.newKey("Acme")
	auth := map[string]string{"Authorization": "Bearer " + key}
	if w := e.do("POST", "/api/report", reportBody("[]"), auth); w.Code != 200 {
		t.Fatalf("first install: %d", w.Code)
	}
	e.now = e.now.Add(5 * time.Minute) // the first install is still reporting
	w := e.do("POST", "/api/report", reportFor(otherInstall), auth)
	if w.Code != 403 {
		t.Fatalf("a second live install must be refused, got %d", w.Code)
	}
	if ra, _ := strconv.Atoi(w.Header().Get("Retry-After")); ra < 590 || ra > 601 {
		t.Fatalf("Retry-After %q, want about 10 minutes (15 minus the 5 already passed)", w.Header().Get("Retry-After"))
	}
	if w := e.do("POST", "/api/support-file", "x", map[string]string{"Authorization": "Bearer " + key, "X-Install-Id": otherInstall}); w.Code != 403 {
		t.Fatalf("support files follow the same rule: %d", w.Code)
	}
	if w := e.do("POST", "/api/report", reportBody("[]"), auth); w.Code != 200 {
		t.Fatalf("the install that holds the licence keeps working: %d", w.Code)
	}
}

func TestReinstallTakesOverAfterQuiet(t *testing.T) {
	e := newEnv(t)
	key := e.newKey("Acme")
	auth := map[string]string{"Authorization": "Bearer " + key}
	old := reportBody(`[{"id":1,"at":"2026-12-15T11:00:00Z","level":"error","source":"wiki","message":"before the reinstall"}]`)
	if w := e.do("POST", "/api/report", old, auth); w.Code != 200 {
		t.Fatal(w.Code)
	}
	e.now = e.now.Add(takeoverAfter + time.Minute) // the old install is gone: same key, new install id
	if w := e.do("POST", "/api/report", reportFor(otherInstall), auth); w.Code != 200 {
		t.Fatalf("a reinstall with the same key must be accepted: %d %s", w.Code, w.Body)
	}
	// while the new install is live the old id cannot come back
	e.now = e.now.Add(5 * time.Minute)
	if w := e.do("POST", "/api/report", reportBody("[]"), auth); w.Code != 403 {
		t.Fatalf("the replaced install must be refused: %d", w.Code)
	}
	c := e.login()
	var list []struct {
		InstallID string `json:"install_id"`
		Status    string `json:"status"`
	}
	json.Unmarshal(e.do("GET", "/admin/api/installs", "", nil, c).Body.Bytes(), &list)
	got := map[string]string{}
	for _, x := range list {
		got[x.InstallID] = x.Status
	}
	if got[installID] != "replaced" || got[otherInstall] == "replaced" || len(list) != 2 {
		t.Fatalf("statuses: %+v", got)
	}
	// the history from before the reinstall is still there for support
	var logs []store.LogLine
	json.Unmarshal(e.do("GET", "/admin/api/installs/"+installID+"/logs", "", nil, c).Body.Bytes(), &logs)
	if len(logs) != 1 || logs[0].Message != "before the reinstall" {
		t.Fatalf("old logs lost: %+v", logs)
	}
}

func TestKeyCheckSaysWhenBusy(t *testing.T) {
	e := newEnv(t)
	key := e.newKey("Acme")
	e.do("POST", "/api/report", reportBody("[]"), map[string]string{"Authorization": "Bearer " + key})
	if w := e.do("GET", "/api/licence", "", map[string]string{"Authorization": "Bearer " + key}); w.Code != 200 {
		t.Fatalf("no install id: plain key check: %d", w.Code)
	}
	if w := e.do("GET", "/api/licence", "", map[string]string{"Authorization": "Bearer " + key, "X-Install-Id": installID}); w.Code != 200 {
		t.Fatalf("the holder: %d", w.Code)
	}
	w := e.do("GET", "/api/licence", "", map[string]string{"Authorization": "Bearer " + key, "X-Install-Id": otherInstall})
	if w.Code != 403 || w.Header().Get("Retry-After") == "" {
		t.Fatalf("another install must be told it's busy: %d", w.Code)
	}
	e.now = e.now.Add(takeoverAfter + time.Minute)
	if w := e.do("GET", "/api/licence", "", map[string]string{"Authorization": "Bearer " + key, "X-Install-Id": otherInstall}); w.Code != 200 {
		t.Fatalf("after the holder went quiet: %d", w.Code)
	}
}

func TestLicencesAreIndependent(t *testing.T) {
	e := newEnv(t)
	k1, k2 := e.newKey("Acme"), e.newKey("Birch")
	if w := e.do("POST", "/api/report", reportBody("[]"), map[string]string{"Authorization": "Bearer " + k1}); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := e.do("POST", "/api/report", reportFor(otherInstall), map[string]string{"Authorization": "Bearer " + k2}); w.Code != 200 {
		t.Fatalf("a different licence is unaffected: %d", w.Code)
	}
}

func TestSupportFilesAreRateLimited(t *testing.T) {
	e := newEnv(t)
	key := e.newKey("Acme")
	hdr := map[string]string{"Authorization": "Bearer " + key, "X-Install-Id": installID}
	if w := e.do("POST", "/api/support-file", "one", hdr); w.Code != 200 {
		t.Fatal(w.Code)
	}
	e.now = e.now.Add(20 * time.Second)
	if w := e.do("POST", "/api/support-file", "two", hdr); w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatalf("got %d", w.Code)
	}
	e.now = e.now.Add(time.Minute)
	if w := e.do("POST", "/api/support-file", "three", hdr); w.Code != 200 {
		t.Fatalf("after the gap: %d", w.Code)
	}
}

func TestFileFirstDoesNotBlockFirstReport(t *testing.T) {
	e := newEnv(t)
	key := e.newKey("Acme")
	if w := e.do("POST", "/api/support-file", "x", map[string]string{"Authorization": "Bearer " + key, "X-Install-Id": installID}); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := e.do("POST", "/api/report", reportBody("[]"), map[string]string{"Authorization": "Bearer " + key}); w.Code != 200 {
		t.Fatalf("a support file must not count as a report: %d", w.Code)
	}
}
