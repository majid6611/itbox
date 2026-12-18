package api

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"
)

type ticketEnv struct {
	*env
	key  string
	sent chan string
}

func newTickets(t *testing.T) *ticketEnv {
	e := newEnv(t)
	x := &ticketEnv{env: e, sent: make(chan string, 20)}
	e.srv.send = func(_ context.Context, text string) error { x.sent <- text; return nil }
	x.key = e.newKey("Acme Dental")
	return x
}

func (x *ticketEnv) hdr(key, install string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + key, "X-Install-Id": install}
}

func (x *ticketEnv) open(title, body string, extra string) (code int, out map[string]any) {
	w := x.do("POST", "/api/tickets", `{"title":`+strconv.Quote(title)+`,"body":`+strconv.Quote(body)+extra+`}`, x.hdr(x.key, installID))
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func (x *ticketEnv) mine(key string) []map[string]any {
	w := x.do("GET", "/api/tickets", "", x.hdr(key, installID))
	var out []map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

func (x *ticketEnv) admin(method, path, body string) (int, []byte) {
	w := x.do(method, path, body, adminHdr, x.login())
	return w.Code, w.Body.Bytes()
}

func (x *ticketEnv) alert(t *testing.T) string {
	t.Helper()
	select {
	case m := <-x.sent:
		return m
	case <-time.After(2 * time.Second):
		t.Fatal("no alert was sent")
		return ""
	}
}

func TestTicketThreadBetweenCustomerAndSupport(t *testing.T) {
	x := newTickets(t)
	code, out := x.open("Calendar won't sync", "Since this morning.", `,"severity":"urgent"`)
	if code != 200 || out["id"].(float64) != 1 {
		t.Fatalf("open: %d %v", code, out)
	}
	if m := x.alert(t); !strings.Contains(m, "Acme Dental") || !strings.Contains(m, "URGENT") || !strings.Contains(m, "Calendar won't sync") {
		t.Errorf("alert: %q", m)
	}
	mine := x.mine(x.key)
	if len(mine) != 1 || mine[0]["status"] != "open" || mine[0]["severity"] != "urgent" || mine[0]["waiting_on"] != "support" {
		t.Fatalf("customer view: %v", mine)
	}
	if mine[0]["customer"] != nil || mine[0]["install_id"] != nil {
		t.Errorf("a client must not be shown the vendor-side fields: %v", mine[0])
	}

	// Support sees it with the customer's name and answers.
	_, body := x.admin("GET", "/admin/api/tickets", "")
	var all []map[string]any
	json.Unmarshal(body, &all)
	if len(all) != 1 || all[0]["customer"] != "Acme Dental" {
		t.Fatalf("support view: %s", body)
	}
	if c, b := x.admin("POST", "/admin/api/tickets/1/reply", `{"body":"Looking into it."}`); c != 200 {
		t.Fatalf("reply: %d %s", c, b)
	}
	mine = x.mine(x.key)
	msgs := mine[0]["messages"].([]any)
	if len(msgs) != 2 || msgs[1].(map[string]any)["author"] != "support" || mine[0]["waiting_on"] != "customer" {
		t.Fatalf("after support's reply: %v", mine[0])
	}

	// The customer answers; support is alerted; closing and replying reopens.
	if w := x.do("POST", "/api/tickets/1/messages", `{"body":"Thanks."}`, x.hdr(x.key, installID)); w.Code != 200 {
		t.Fatalf("customer reply: %d %s", w.Code, w.Body)
	}
	if m := x.alert(t); !strings.Contains(m, "Reply on ticket #1") {
		t.Errorf("reply alert: %q", m)
	}
	if c, _ := x.admin("POST", "/admin/api/tickets/1/close", ""); c != 200 {
		t.Fatal("close")
	}
	if x.mine(x.key)[0]["status"] != "closed" {
		t.Error("closed ticket should read closed")
	}
	x.do("POST", "/api/tickets/1/messages", `{"body":"It happened again."}`, x.hdr(x.key, installID))
	if got := x.mine(x.key)[0]; got["status"] != "open" || got["closed_at"] != nil {
		t.Errorf("a reply must reopen: %v", got)
	}
}

func TestACustomerNeverSeesOrAnswersAnotherCustomersTicket(t *testing.T) {
	x := newTickets(t)
	x.open("Ours", "private details", "")
	other := x.newKey("Birch Law")
	if got := x.mine(other); len(got) != 0 {
		t.Fatalf("another licence sees: %v", got)
	}
	if w := x.do("POST", "/api/tickets/1/messages", `{"body":"hi"}`, x.hdr(other, "99999999-aaaa-bbbb-cccc-000000000000")); w.Code != 404 {
		t.Fatalf("replying to someone else's ticket: %d", w.Code)
	}
}

func TestTicketsNeedAValidLicence(t *testing.T) {
	x := newTickets(t)
	for _, key := range []string{"", "nope"} {
		if w := x.do("POST", "/api/tickets", `{"title":"x","body":"y"}`, x.hdr(key, installID)); w.Code != 401 {
			t.Errorf("key %q: %d", key, w.Code)
		}
		if w := x.do("GET", "/api/tickets", "", x.hdr(key, installID)); w.Code != 401 {
			t.Errorf("list, key %q: %d", key, w.Code)
		}
	}
	// revoked
	x.do("POST", "/admin/api/licences/1/revoke", "", adminHdr, x.login())
	if code, _ := x.open("late", "still here", ""); code != 401 {
		t.Errorf("a revoked licence opened a ticket: %d", code)
	}
}

func TestSupportEndpointsNeedTheSupportLogin(t *testing.T) {
	x := newTickets(t)
	x.open("t", "b", "")
	for _, r := range [][2]string{{"GET", "/admin/api/tickets"}, {"POST", "/admin/api/tickets/1/reply"}, {"POST", "/admin/api/tickets/1/close"}, {"POST", "/admin/api/tickets/1/reopen"}} {
		if w := x.do(r[0], r[1], `{"body":"x"}`, adminHdr); w.Code != 401 {
			t.Errorf("%v without login: %d", r, w.Code)
		}
	}
}

func TestTicketLimitsAndValidation(t *testing.T) {
	x := newTickets(t)
	for _, c := range []struct{ title, body string }{{"", "b"}, {"t", ""}, {"   ", "b"}, {strings.Repeat("t", 121), "b"}, {"t", strings.Repeat("b", 5001)}} {
		if code, _ := x.open(c.title, c.body, ""); code != 400 {
			t.Errorf("%q/%d chars: got %d", c.title, len(c.body), code)
		}
	}
	for i := 0; i < 5; i++ {
		if code, _ := x.open("t"+strconv.Itoa(i), "b", ""); code != 200 {
			t.Fatalf("ticket %d refused: %d", i, code)
		}
	}
	w := x.do("POST", "/api/tickets", `{"title":"six","body":"b"}`, x.hdr(x.key, installID))
	if w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatalf("the sixth ticket in an hour: %d %v", w.Code, w.Header())
	}
	x.e().now = x.e().now.Add(61 * time.Minute)
	if code, _ := x.open("later", "b", ""); code != 200 {
		t.Errorf("after the hour: %d", code)
	}
}

func (x *ticketEnv) e() *env { return x.env }

func TestTicketCanCarryTheSupportFileSentWithIt(t *testing.T) {
	x := newTickets(t)
	if w := x.do("POST", "/api/support-file", "diagnostics here", x.hdr(x.key, installID)); w.Code != 200 {
		t.Fatalf("file: %d", w.Code)
	}
	x.open("with file", "b", `,"attach_file":true`)
	x.open("no file asked", "b", "")
	_, body := x.admin("GET", "/admin/api/tickets", "")
	var all []map[string]any
	json.Unmarshal(body, &all)
	byTitle := map[string]map[string]any{}
	for _, tk := range all {
		byTitle[tk["title"].(string)] = tk
	}
	if byTitle["with file"]["file_id"] == nil || byTitle["no file asked"]["file_id"] != nil {
		t.Errorf("file links: %v", all)
	}
	// An old file is not attached.
	x.e().now = x.e().now.Add(time.Hour)
	x.open("stale file", "b", `,"attach_file":true`)
	_, body = x.admin("GET", "/admin/api/tickets", "")
	json.Unmarshal(body, &all)
	for _, tk := range all {
		if tk["title"] == "stale file" && tk["file_id"] != nil {
			t.Errorf("a file from an hour ago was attached: %v", tk)
		}
	}
}

func TestOneLiveInstallRuleAppliesToTickets(t *testing.T) {
	x := newTickets(t)
	if w := x.do("POST", "/api/report", reportBody("[]"), x.hdr(x.key, installID)); w.Code != 200 {
		t.Fatalf("report: %d", w.Code)
	}
	x.e().now = x.e().now.Add(2 * time.Minute)
	w := x.do("POST", "/api/tickets", `{"title":"x","body":"y"}`, x.hdr(x.key, "99999999-aaaa-bbbb-cccc-000000000000"))
	if w.Code != 403 {
		t.Fatalf("a second live install opened a ticket: %d", w.Code)
	}
}
