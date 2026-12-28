package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// stub answers like the provider's documented API and records what was asked.
func stub(t *testing.T, answers map[string]string, seen *[]string) *httptest.Server {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		key := r.Method + " " + r.URL.EscapedPath()
		auth := r.Header.Get("X-API-KEY")
		if u, p, ok := r.BasicAuth(); ok {
			auth = u + ":" + p
		}
		*seen = append(*seen, strings.TrimSpace(key+" "+auth+" "+string(body)))
		answer, ok := answers[key]
		if !ok {
			w.WriteHeader(404)
			io.WriteString(w, `{"message":"no such thing"}`)
			return
		}
		if status, rest, found := strings.Cut(answer, "!"); found {
			code := map[string]int{"207": 207, "401": 401, "402": 402, "422": 422, "429": 429}[status]
			w.WriteHeader(code)
			answer = rest
		}
		io.WriteString(w, answer)
	}))
	t.Cleanup(s.Close)
	return s
}

func js(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestMigadu(t *testing.T) {
	var seen []string
	s := stub(t, map[string]string{
		"GET /domains":                            `{"domains":[{"name":"acme.test","state":"active"}]}`,
		"GET /domains/acme.test/mailboxes":        `{"mailboxes":[{"address":"ann@acme.test","local_part":"ann","name":"Ann","may_receive":true,"may_access_imap":true,"storage_usage":0.5}]}`,
		"POST /domains/acme.test/mailboxes":       `{}`,
		"PUT /domains/acme.test/mailboxes/ann":    `{}`,
		"DELETE /domains/acme.test/mailboxes/ann": `{}`,
		"GET /domains/acme.test/aliases":          `{"aliases":[{"address":"info@acme.test","destinations":["ann@acme.test"]}]}`,
		"POST /domains/acme.test/aliases":         `{}`,
		"DELETE /domains/acme.test/aliases/info":  `{}`,
	}, &seen)
	a, ok := NewAdmin("migadu", s.URL, "owner@acme.test", "k3y", s.Client())
	if !ok {
		t.Fatal("no adapter")
	}
	ctx := context.Background()
	domains, err := a.Domains(ctx)
	if err != nil || js(domains) != `[{"name":"acme.test","status":"active"}]` {
		t.Fatal(js(domains), err)
	}
	boxes, err := a.Mailboxes(ctx, "acme.test")
	if err != nil || js(boxes) != `[{"address":"ann@acme.test","name":"Ann","active":true,"used_mb":512,"quota_mb":0}]` {
		t.Fatal(js(boxes), err)
	}
	aliases, err := a.Aliases(ctx, "acme.test")
	if err != nil || js(aliases) != `[{"address":"info@acme.test","to":["ann@acme.test"]}]` {
		t.Fatal(js(aliases), err)
	}
	for _, err := range []error{
		a.CreateMailbox(ctx, "acme.test", "bob", "Bob", "secret-pw"),
		a.SetActive(ctx, "ann@acme.test", false),
		a.SetPassword(ctx, "ann@acme.test", "new-pw"),
		a.DeleteMailbox(ctx, "ann@acme.test"),
		a.CreateAlias(ctx, "acme.test", "info", []string{"ann@acme.test", "bob@acme.test"}),
		a.DeleteAlias(ctx, "info@acme.test"),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	all := strings.Join(seen, "\n")
	for _, want := range []string{
		"GET /domains owner@acme.test:k3y",
		`POST /domains/acme.test/mailboxes owner@acme.test:k3y {"local_part":"bob","name":"Bob","password":"secret-pw"}`,
		`PUT /domains/acme.test/mailboxes/ann owner@acme.test:k3y {"may_access_imap":false,"may_access_pop3":false,"may_receive":false,"may_send":false}`,
		`PUT /domains/acme.test/mailboxes/ann owner@acme.test:k3y {"password":"new-pw"}`,
		"DELETE /domains/acme.test/mailboxes/ann ",
		`{"destinations":"ann@acme.test,bob@acme.test","local_part":"info"}`,
		"DELETE /domains/acme.test/aliases/info ",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("never sent %s in\n%s", want, all)
		}
	}
	if _, can := a.(AppPasswords); can {
		t.Error("Migadu has no app passwords")
	}
}

func TestAtriomail(t *testing.T) {
	var seen []string
	s := stub(t, map[string]string{
		"GET /domains":                    `{"data":[{"id":7,"domain_name":"acme.test","active":true,"provisioning_state":"ready"}],"meta":{"current_page":1,"last_page":1}}`,
		"GET /mailboxes":                  `{"data":[{"id":3,"username":"ann@acme.test","name":"Ann","domain":"acme.test","active":true,"quota":15360,"quota_used":1048576}],"meta":{"current_page":1,"last_page":1}}`,
		"POST /mailboxes":                 `{"data":{}}`,
		"PUT /mailboxes/3":                `{"data":{}}`,
		"DELETE /mailboxes/3":             `{"message":"ok"}`,
		"POST /mailboxes/3/app-passwords": `{"data":{"password":"app-pw-123"}}`,
		"GET /forwarders":                 `{"data":[{"id":9,"address":"info@acme.test","goto_array":["ann@acme.test"],"domain":"acme.test"}],"meta":{"current_page":1,"last_page":1}}`,
		"POST /forwarders":                `207!{"message":"Forwarder created in database but failed to sync with Mailcow"}`,
		"DELETE /forwarders/9":            `{"message":"ok"}`,
	}, &seen)
	a, _ := NewAdmin("atriomail", s.URL, "", "k3y", s.Client())
	ctx := context.Background()
	if d, err := a.Domains(ctx); err != nil || js(d) != `[{"name":"acme.test","status":"ready"}]` {
		t.Fatal(js(d), err)
	}
	boxes, err := a.Mailboxes(ctx, "acme.test")
	if err != nil || js(boxes) != `[{"address":"ann@acme.test","name":"Ann","active":true,"used_mb":1,"quota_mb":15360}]` {
		t.Fatal(js(boxes), err)
	}
	for _, err := range []error{
		a.CreateMailbox(ctx, "acme.test", "bob", "Bob", "secret-pw"),
		a.SetActive(ctx, "ann@acme.test", false),
		a.DeleteMailbox(ctx, "ann@acme.test"),
		a.DeleteAlias(ctx, "info@acme.test"),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	pw, err := a.(AppPasswords).AppPassword(ctx, "ann@acme.test", "ITBox ann")
	if err != nil || pw != "app-pw-123" {
		t.Fatal(pw, err)
	}
	// "Saved here but not on the mail server" is a failure, not a success.
	var said *Error
	if err := a.CreateAlias(ctx, "acme.test", "info", []string{"ann@acme.test"}); !errors.As(err, &said) || !strings.Contains(said.Message, "failed to sync") {
		t.Fatal(err)
	}
	all := strings.Join(seen, "\n")
	for _, want := range []string{
		`POST /mailboxes k3y {"domain_id":7,"local_part":"bob","name":"Bob","password":"secret-pw"}`,
		`PUT /mailboxes/3 k3y {"active":false,"revoke_sessions":true}`,
		`POST /mailboxes/3/app-passwords k3y {"name":"ITBox ann","protocols":["imap","smtp"]}`,
		`POST /forwarders k3y {"domain_id":7,"goto_array":["ann@acme.test"],"local_part":"info"}`,
	} {
		if !strings.Contains(all, want) {
			t.Errorf("never sent %s in\n%s", want, all)
		}
	}
	// Someone else's mailbox is never matched by a partial name.
	if err := a.DeleteMailbox(ctx, "an@acme.test"); err == nil {
		t.Fatal("deleted a different mailbox")
	}
}

func TestProviderErrorsAreReadable(t *testing.T) {
	var seen []string
	s := stub(t, map[string]string{
		"GET /domains":                     `401!{"message":"Invalid API key"}`,
		"GET /domains/acme.test/mailboxes": `429!{"message":"slow down"}`,
		"GET /domains/acme.test/aliases":   `422!{"message":"invalid","errors":{"local_part":["Already taken."]}}`,
	}, &seen)
	a, _ := NewAdmin("migadu", s.URL, "u@acme.test", "bad", s.Client())
	_, e1 := a.Domains(context.Background())
	_, e2 := a.Mailboxes(context.Background(), "acme.test")
	_, e3 := a.Aliases(context.Background(), "acme.test")
	for i, c := range []struct {
		err  error
		want string
	}{{e1, "API key"}, {e2, "Too many requests"}, {e3, "Already taken."}} {
		var said *Error
		if !errors.As(c.err, &said) || !strings.Contains(said.Message, c.want) {
			t.Errorf("%d: %v", i, c.err)
		}
	}
}
