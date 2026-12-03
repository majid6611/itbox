package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPostWebhookSendsTextForSlackAndDiscord(t *testing.T) {
	var got map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
	}))
	defer srv.Close()
	if err := postWebhook(context.Background(), srv.URL, "hello"); err != nil {
		t.Fatal(err)
	}
	if got["text"] != "hello" || got["content"] != "hello" {
		t.Fatalf("body %v", got)
	}
}

func TestPostWebhookReportsFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer srv.Close()
	if err := postWebhook(context.Background(), srv.URL, "x"); err == nil {
		t.Fatal("a 500 should be an error")
	}
}

func TestValidWebhook(t *testing.T) {
	for _, ok := range []string{"", "https://hooks.slack.com/services/x", "http://10.0.0.5/hook"} {
		if err := validWebhook(ok); err != nil {
			t.Errorf("%q rejected: %v", ok, err)
		}
	}
	for _, bad := range []string{"hooks.slack.com/x", "ftp://x/y", "javascript:alert(1)", "https://"} {
		if validWebhook(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
