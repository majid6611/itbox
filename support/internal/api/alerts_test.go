package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type alertEnv struct {
	*env
	sent []string
	fail bool
	key  string
}

func newAlertEnv(t *testing.T) *alertEnv {
	a := &alertEnv{env: newEnv(t)}
	a.key = a.newKey("Acme")
	a.srv.send = func(ctx context.Context, text string) error {
		if a.fail {
			return errors.New("webhook down")
		}
		a.sent = append(a.sent, text)
		return nil
	}
	return a
}

func (a *alertEnv) report(check string) {
	a.t.Helper()
	body := strings.Replace(reportBody("[]"), `"status":"ok"`, `"status":"`+check+`"`, 1)
	if w := a.do("POST", "/api/report", body, map[string]string{"Authorization": "Bearer " + a.key}); w.Code != 200 {
		a.t.Fatalf("report: %d %s", w.Code, w.Body)
	}
}

func (a *alertEnv) check() {
	a.t.Helper()
	if err := a.srv.checkAlerts(context.Background()); err != nil {
		a.t.Fatal(err)
	}
}

func (a *alertEnv) minutes(n int) { a.now = a.now.Add(time.Duration(n) * time.Minute) }

func (a *alertEnv) want(n int) {
	a.t.Helper()
	if len(a.sent) != n {
		a.t.Fatalf("want %d messages, have %d: %q", n, len(a.sent), a.sent)
	}
}

func TestProblemThenRecoveryAreEachAnnouncedOnce(t *testing.T) {
	a := newAlertEnv(t)
	a.check() // alerting starts with nothing to report
	a.report("ok")
	a.check()
	a.want(0)

	a.minutes(5)
	a.report("bad")
	a.check()
	a.want(1)
	if !strings.Contains(a.sent[0], "Acme") || !strings.Contains(a.sent[0], "bad") || !strings.Contains(a.sent[0], "Disk space") {
		t.Fatalf("message should name the client and the reason: %q", a.sent[0])
	}
	for i := 0; i < 3; i++ { // still down: no repeats
		a.minutes(1)
		a.check()
	}
	a.want(1)

	a.minutes(5)
	a.report("ok")
	a.check()
	a.want(2)
	if !strings.Contains(a.sent[1], "healthy again") {
		t.Fatalf("recovery: %q", a.sent[1])
	}
	a.check()
	a.want(2)
}

func TestGoingQuietIsAnnouncedAsOffline(t *testing.T) {
	a := newAlertEnv(t)
	a.check()
	a.report("ok")
	a.check()
	a.minutes(10) // reports normally come every 5 minutes: not yet worrying
	a.check()
	a.want(0)
	a.minutes(15) // 25 minutes of silence
	a.check()
	a.want(1)
	if !strings.Contains(a.sent[0], "offline") {
		t.Fatalf("got %q", a.sent[0])
	}
	a.report("ok")
	a.check()
	a.want(2)
}

func TestWarningsDoNotAlert(t *testing.T) {
	a := newAlertEnv(t)
	a.check()
	a.report("warn")
	a.check()
	a.want(0)
}

func TestSwitchingAlertsOnDoesNotAnnounceExistingProblems(t *testing.T) {
	a := newAlertEnv(t)
	a.report("bad") // already down before alerting was ever on
	a.check()
	a.check()
	a.want(0)
	a.minutes(5)
	a.report("ok")
	a.check()
	a.want(1) // but its recovery is news
	if !strings.Contains(a.sent[0], "healthy again") {
		t.Fatal(a.sent[0])
	}
}

func TestReplacedAndRevokedInstallsStayQuiet(t *testing.T) {
	a := newAlertEnv(t)
	a.check()
	a.report("ok")
	a.check()
	c := a.login()
	a.do("POST", "/admin/api/licences/1/revoke", "", map[string]string{"X-Requested-With": "support"}, c)
	a.minutes(60) // it is silent now, but the licence is revoked: not an outage
	a.check()
	a.want(0)
}

func TestFailedDeliveryIsRetriedNotLost(t *testing.T) {
	a := newAlertEnv(t)
	a.check()
	a.report("bad")
	a.fail = true
	if err := a.srv.checkAlerts(context.Background()); err == nil {
		t.Fatal("a failed delivery must be reported as an error")
	}
	a.want(0)
	a.fail = false
	a.minutes(1)
	a.check()
	a.want(1) // delivered on the next check, exactly once
	a.check()
	a.want(1)
}

func TestNewClientThatStartsBadIsAnnounced(t *testing.T) {
	a := newAlertEnv(t)
	a.check()
	a.report("bad")
	a.check()
	a.want(1)
}

func TestAlertTestEndpoint(t *testing.T) {
	a := newAlertEnv(t)
	c := a.login()
	h := map[string]string{"X-Requested-With": "support"}
	var st struct{ Configured bool }
	json.Unmarshal(a.do("GET", "/admin/api/alerts", "", nil, c).Body.Bytes(), &st)
	if !st.Configured {
		t.Fatal("should report configured")
	}
	if w := a.do("POST", "/admin/api/alerts/test", "", h, c); w.Code != 200 || len(a.sent) != 1 {
		t.Fatalf("test alert: %d %q", w.Code, a.sent)
	}
	a.fail = true
	if w := a.do("POST", "/admin/api/alerts/test", "", h, c); w.Code != 502 {
		t.Fatalf("webhook failure must be visible: %d", w.Code)
	}
	a.srv.send = nil
	if w := a.do("POST", "/admin/api/alerts/test", "", h, c); w.Code != 400 {
		t.Fatalf("not configured: %d", w.Code)
	}
	if w := a.do("POST", "/admin/api/alerts/test", "", nil, c); w.Code != 403 {
		t.Fatalf("needs the header like every other POST: %d", w.Code)
	}
	if w := a.do("POST", "/admin/api/alerts/test", "", h); w.Code != 401 {
		t.Fatalf("needs a session: %d", w.Code)
	}
}

func TestWebhookPayloadWorksForSlackAndDiscord(t *testing.T) {
	var got map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
	}))
	defer srv.Close()
	if err := postWebhook(context.Background(), srv.URL, "hello"); err != nil {
		t.Fatal(err)
	}
	if got["text"] != "hello" || got["content"] != "hello" {
		t.Fatalf("slack reads text, discord reads content: %v", got)
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer bad.Close()
	if postWebhook(context.Background(), bad.URL, "x") == nil {
		t.Fatal("a 500 must be an error")
	}
	if validWebhook("javascript:alert(1)") || validWebhook("") || !validWebhook("https://hooks.example/x") {
		t.Fatal("webhook validation")
	}
}
