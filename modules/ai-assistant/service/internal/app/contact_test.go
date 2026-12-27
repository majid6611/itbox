package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestNumbersAndAddressesComeFromTheSentence(t *testing.T) {
	text := "save Sara, +1 (403) 555-0100 and sara@acme.ca, met 2026-12-27, room 12"
	if got := phonesIn(text); !slices.Equal(got, []string{"+1 (403) 555-0100"}) {
		t.Errorf("phones %q", got)
	}
	if got := emailsIn(text); !slices.Equal(got, []string{"sara@acme.ca"}) {
		t.Errorf("emails %q", got)
	}
}

func TestOnlyContactLikeMessagesAreLookedAt(t *testing.T) {
	for _, yes := range []string{"add Sara to my contacts", "Ben's number is 403 555 0199", "his email is b@x.io", "please save this phone"} {
		if !mightBeContact(yes) {
			t.Errorf("should be looked at: %q", yes)
		}
	}
	for _, no := range []string{"How much leave do I get?", "what is the office phone policy?", "the 2 new laptops"} {
		if mightBeContact(no) {
			t.Errorf("an ordinary question: %q", no)
		}
	}
}

func TestNamesMustHaveBeenTyped(t *testing.T) {
	const text = "add sara ahmadi from acme"
	if got := typed("Sara Ahmadi", text); got != "Sara Ahmadi" {
		t.Errorf("got %q", got)
	}
	if got := typed("sara ahmadi", text); got != "Sara Ahmadi" {
		t.Errorf("capitals: %q", got)
	}
	if got := typed("John Smith", text); got != "" {
		t.Errorf("invented: %q", got)
	}
	if got := typed("Globex.com", "add maria@globex.com"); got != "" {
		t.Errorf("taken from the address: %q", got)
	}
}

func TestChatOffersAContactWithoutSavingIt(t *testing.T) {
	f := newFixture(t)
	f.choose()
	answer := `{"wants_contact":true,"name":"Sara Ahmadi","organization":"Globex","title":""}`
	engine := f.a.Engine
	f.a.Engine = serveTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/chat" {
			replyJSON(w, map[string]any{"message": map[string]string{"content": answer}})
			return
		}
		res, err := http.Get(engine + r.URL.Path)
		if err == nil {
			defer res.Body.Close()
			copyTo(w, res)
		}
	})
	available := true
	platform := f.a.Platform
	f.a.Platform = serveTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("the assistant must not write: %s %s", r.Method, r.URL.Path)
		}
		if r.URL.Path == "/api/portal/modules" {
			replyJSON(w, map[string]bool{"contacts_available": available})
			return
		}
		res, err := http.DefaultClient.Do(mustRequest(r, platform+r.URL.String()))
		if err == nil {
			w.WriteHeader(res.StatusCode)
		}
	})
	const q = `{"question":"add Sara Ahmadi from Acme to the company contacts, 403 555 0100"}`
	status, out := f.do("POST", "/api/portal/ai/ask", "ann", q)
	c, _ := out["contact"].(map[string]any)
	if status != 200 || c == nil || c["name"] != "Sara Ahmadi" || c["book"] != "company" || c["organization"] != nil {
		t.Fatalf("offer: %d %v", status, out)
	}
	if phones := c["phones"].([]any); len(phones) != 1 || phones[0] != "403 555 0100" {
		t.Errorf("phones %v", phones)
	}
	// Without the Contacts page it is an ordinary question.
	available = false
	if _, out := f.do("POST", "/api/portal/ai/ask", "ann", q); out["contact"] != nil {
		t.Errorf("no contacts module: %v", out)
	}
}

func serveTest(t *testing.T, h http.HandlerFunc) string {
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s.URL
}

func replyJSON(w http.ResponseWriter, v any) { json.NewEncoder(w).Encode(v) }

func copyTo(w http.ResponseWriter, res *http.Response) {
	w.WriteHeader(res.StatusCode)
	io.Copy(w, res.Body)
}

func TestTheModelDecidesBeforeItNames(t *testing.T) {
	sent, err := json.Marshal(map[string]any{"format": contactSchema})
	if err != nil || bytes.Index(sent, []byte(`"wants_contact"`)) > bytes.Index(sent, []byte(`"name"`)) {
		t.Errorf("field order: %s %v", sent, err)
	}
}
