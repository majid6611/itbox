package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdminManagesAndAssignsMailboxes(t *testing.T) {
	f := newFixture(t)
	var seen []string
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		seen = append(seen, r.Method+" "+r.URL.Path+" "+r.Header.Get("X-API-KEY")+" "+string(body))
		switch r.Method + " " + r.URL.Path {
		case "GET /domains":
			io.WriteString(w, `{"data":[{"id":7,"domain_name":"acme.test"}],"meta":{"last_page":1}}`)
		case "GET /mailboxes":
			io.WriteString(w, `{"data":[{"id":3,"username":"new@acme.test","domain":"acme.test"}],"meta":{"last_page":1}}`)
		case "POST /mailboxes/3/app-passwords":
			io.WriteString(w, `{"data":{"password":"pw-new@acme.test"}}`)
		default:
			io.WriteString(w, `{}`)
		}
	}))
	defer api.Close()
	f.a.API = api.Client()
	body := strings.Replace(f.settings(), `"provider":"other"`, `"provider":"atriomail","api_url":"`+api.URL+`","api_key":"k3y"`, 1)
	f.ok("boss", "PUT", "/api/email/settings", body, nil)

	// The key is stored encrypted and never sent back.
	_, page := f.call("boss", "GET", "/api/email/settings", "")
	var stored string
	f.db.QueryRow(t.Context(), `SELECT api_key FROM mail_settings`).Scan(&stored)
	if strings.Contains(string(page), "k3y") || strings.Contains(stored, "k3y") || !strings.Contains(string(page), `"has_key":true`) {
		t.Fatalf("key: %s / %s", page, stored)
	}

	f.mail.mailbox(t, "new@acme.test")
	f.ok("boss", "POST", "/api/email/mailboxes", `{"domain":"acme.test","local":"new","name":"New Person","password":"their-own-password","person":"ann"}`, nil)
	var accounts []account
	accounts, err := f.a.accounts(t.Context(), ``)
	if err != nil || len(accounts) != 1 || accounts[0].Username != "ann" {
		t.Fatalf("not connected: %+v %v", accounts, err)
	}
	// ITBox keeps the app password, not the person's.
	password, _ := f.a.Box.Open(accounts[0].password, "ann")
	if password != "pw-new@acme.test" {
		t.Fatalf("kept %q", password)
	}
	for body, want := range map[string]int{
		`{"domain":"acme.test","local":"a/../b","name":"x","password":"long-enough-pw"}`:               400,
		`{"domain":"acme.test","local":"ok","name":"x","password":"short"}`:                            400,
		`{"domain":"acme.test","local":"ok","name":"x","password":"long-enough-pw","person":"nobody"}`: 400,
	} {
		if code, out := f.call("boss", "POST", "/api/email/mailboxes", body); code != want {
			t.Errorf("%s: %d %s", body, code, out)
		}
	}
	for _, call := range []string{"/api/email/domains", "/api/email/mailboxes?domain=acme.test"} {
		if code, _ := f.call("ann", "GET", call, ""); code != 401 {
			t.Errorf("employee reached %s", call)
		}
	}
	// A saved key is never sent to a newly typed address.
	f.ok("boss", "PUT", "/api/email/settings", strings.Replace(strings.Replace(body, api.URL, "https://elsewhere.test", 1), `"api_key":"k3y",`, "", 1), nil)
	if code, _ := f.call("boss", "GET", "/api/email/domains", ""); code != 409 {
		t.Fatalf("old key kept: %d", code)
	}
	// Deleting at the provider removes the local copies too.
	f.ok("boss", "PUT", "/api/email/settings", body, nil)
	f.ok("boss", "DELETE", "/api/email/mailboxes?address=new@acme.test", "", nil)
	if left, _ := f.a.accounts(t.Context(), ``); len(left) != 0 {
		t.Fatalf("left %+v", left)
	}
}
