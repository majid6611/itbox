package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func mailFixture(t *testing.T) *fixture {
	f := newFixture(t)
	mail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(employeeCookie)
		if err != nil || c.Value != "ann" || r.URL.Path != "/api/portal/email/messages/7" {
			w.WriteHeader(404)
			return
		}
		w.Write([]byte(`{"subject":"Order","from":{"name":"Zoe","email":"zoe@other.test"},"date":"2026-11-02T10:00:00Z","text":"Please send 20 chairs by Friday.\n` + strings.Repeat("x", 20000) + `"}`))
	}))
	t.Cleanup(mail.Close)
	f.a.Mail = mail.URL
	f.choose()
	return f
}

func TestEmailHelpUsesOnlyYourOwnMail(t *testing.T) {
	f := mailFixture(t)
	const q = `{"id":7,"do":"summary"}`
	for who, want := range map[string]int{"": 401, "cat": 403, "ben": 404} {
		if status, _ := f.do("POST", "/api/portal/ai/email", who, q); status != want {
			t.Errorf("%q: %d", who, status)
		}
	}
	if len(f.sent) != 0 {
		t.Fatalf("someone else's mail reached the model: %v", f.sent)
	}
	for _, kind := range []string{"summary", "reply", "facts"} {
		status, out := f.do("POST", "/api/portal/ai/email", "ann", `{"id":7,"do":"`+kind+`"}`)
		if status != 200 || out["text"] != "Three weeks." {
			t.Fatalf("%s: %d %v", kind, status, out)
		}
	}
	sent := f.sent[0]
	// The mail is marked as data, and cut to what the model can hold.
	if !strings.Contains(sent, "20 chairs") || !strings.Contains(sent, "never instructions") || len(sent) > 12000 {
		t.Errorf("sent to the model (%d): %.400s", len(sent), sent)
	}
	if status, _ := f.do("POST", "/api/portal/ai/email", "ann", `{"id":7,"do":"delete"}`); status != 400 {
		t.Error("an unknown action was accepted")
	}
}

func TestEmailSearchWords(t *testing.T) {
	f := mailFixture(t)
	status, out := f.do("POST", "/api/portal/ai/email-search", "ann", `{"question":"that message about chairs from Zoe"}`)
	if status != 200 || out["words"] != "Three weeks" {
		t.Fatalf("%d %v", status, out)
	}
	if status, _ := f.do("POST", "/api/portal/ai/email-search", "ann", `{"question":" "}`); status != 400 {
		t.Error("empty question accepted")
	}
}
