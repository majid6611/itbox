package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestScrubHidesEmails(t *testing.T) {
	got := scrub("Device removed: laptop (anna.k@firm.example.com) by bob@x.io")
	if strings.Contains(got, "@") {
		t.Fatalf("email survived: %q", got)
	}
}

func TestLicenceValid(t *testing.T) {
	if licenceValid("") || !licenceValid("ABC-123") {
		t.Fatal("empty key must not count, any other key does for now")
	}
}

func TestMonitorEnabledNeedsEverything(t *testing.T) {
	on := licenceRow{Key: "k", SendMonitoring: true}
	cases := []struct {
		url  string
		l    licenceRow
		want bool
	}{
		{"https://m.example", on, true},
		{"off", on, false},
		{"", on, false},
		{"https://m.example", licenceRow{Key: "", SendMonitoring: true}, false},
		{"https://m.example", licenceRow{Key: "k", SendMonitoring: false}, false},
	}
	for _, c := range cases {
		if got := (&Server{MonitorURL: c.url}).monitorEnabled(c.l); got != c.want {
			t.Errorf("url=%q licence=%+v: got %v want %v", c.url, c.l, got, c.want)
		}
	}
}

func TestPostSendsKeyAndPayload(t *testing.T) {
	var gotAuth, gotID, gotPath string
	var got Report
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotID, gotPath = r.Header.Get("Authorization"), r.Header.Get("X-Install-ID"), r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&got)
	}))
	defer srv.Close()
	s := &Server{MonitorURL: srv.URL + "/"}
	err := s.post(context.Background(), licenceRow{InstallID: "inst-1", Key: "KEY"}, &Report{InstallID: "inst-1", Logs: []reportLog{{ID: 5}}})
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer KEY" || gotID != "inst-1" || gotPath != "/api/report" || got.InstallID != "inst-1" || len(got.Logs) != 1 {
		t.Fatalf("auth=%q id=%q path=%q report=%+v", gotAuth, gotID, gotPath, got)
	}
}

func TestPostReportsRejectedLicence(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) }))
	defer srv.Close()
	err := (&Server{MonitorURL: srv.URL}).post(context.Background(), licenceRow{Key: "K"}, &Report{})
	if err == nil || !strings.Contains(err.Error(), "rejected the licence") {
		t.Fatalf("got %v", err)
	}
}

func TestKeyKnown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer GOOD":
			w.WriteHeader(200)
		case "Bearer BAD":
			w.WriteHeader(401)
		default:
			w.WriteHeader(500)
		}
	}))
	defer srv.Close()
	s := &Server{MonitorURL: srv.URL}
	ctx := context.Background()
	if ok, err := s.keyKnown(ctx, "GOOD", "inst"); !ok || err != nil {
		t.Fatalf("good key: %v %v", ok, err)
	}
	if ok, err := s.keyKnown(ctx, "BAD", "inst"); ok || err != nil {
		t.Fatalf("bad key must be a clear no, got %v %v", ok, err)
	}
	if _, err := s.keyKnown(ctx, "OTHER", "inst"); err == nil {
		t.Fatal("a server error must not be read as a no")
	}
	srv.Close()
	if _, err := s.keyKnown(ctx, "GOOD", "inst"); err == nil {
		t.Fatal("unreachable server must be an error, not a no")
	}
}

func TestPostSupportFile(t *testing.T) {
	var auth, id, ctype, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth, id, ctype = r.Header.Get("Authorization"), r.Header.Get("X-Install-Id"), r.Header.Get("Content-Type")
		b := new(strings.Builder)
		_, _ = io.Copy(b, r.Body)
		body = b.String()
		if r.URL.Path != "/api/support-file" {
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	s := &Server{MonitorURL: srv.URL}
	if err := s.postSupportFile(context.Background(), licenceRow{InstallID: "inst-1", Key: "KEY"}, "diagnostics text"); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer KEY" || id != "inst-1" || body != "diagnostics text" || !strings.HasPrefix(ctype, "text/plain") {
		t.Fatalf("auth=%q id=%q type=%q body=%q", auth, id, ctype, body)
	}
	rej := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) }))
	defer rej.Close()
	err := (&Server{MonitorURL: rej.URL}).postSupportFile(context.Background(), licenceRow{Key: "K"}, "x")
	if err == nil || !strings.Contains(err.Error(), "rejected the licence") {
		t.Fatalf("got %v", err)
	}
}

func TestTooSoonIsNotAFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(429)
	}))
	defer srv.Close()
	s := &Server{MonitorURL: srv.URL}
	if err := s.post(context.Background(), licenceRow{Key: "K"}, &Report{}); !errors.Is(err, errTooSoon) {
		t.Fatalf("report 429 must be errTooSoon, got %v", err)
	}
	if err := s.postSupportFile(context.Background(), licenceRow{Key: "K"}, "x"); !errors.Is(err, errFileTooSoon) {
		t.Fatalf("file 429 must be errFileTooSoon, got %v", err)
	}
}

func TestBusyLicenceIsExplainedNotRejected(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("X-Install-Id"), "mine") {
			t.Errorf("the install id must be sent, got %q", r.Header.Get("X-Install-Id"))
		}
		w.Header().Set("Retry-After", "601")
		w.WriteHeader(403)
	}))
	defer srv.Close()
	s := &Server{MonitorURL: srv.URL}
	_, err := s.keyKnown(context.Background(), "K", "mine")
	var busy *licenceBusyError
	if !errors.As(err, &busy) || busy.minutes() != 11 {
		t.Fatalf("want a busy error of 11 minutes, got %v", err)
	}
	if !strings.Contains(busy.Error(), "reinstalled") || !strings.Contains(busy.Error(), "11 minutes") {
		t.Fatalf("message: %q", busy.Error())
	}
	if err := s.post(context.Background(), licenceRow{Key: "K", InstallID: "mine"}, &Report{}); !errors.As(err, &busy) {
		t.Fatalf("report 403 must be the busy error, got %v", err)
	}
	if err := s.postSupportFile(context.Background(), licenceRow{Key: "K", InstallID: "mine"}, "x"); !errors.As(err, &busy) {
		t.Fatalf("file 403 must be the busy error, got %v", err)
	}
}

func TestNextReportWait(t *testing.T) {
	cases := []struct {
		err  error
		want time.Duration
	}{
		{nil, reportEvery},
		{errors.New("network down"), reportEvery},
		{&tooSoonError{wait: 90 * time.Second}, 92 * time.Second},
		{&tooSoonError{wait: time.Hour}, reportEvery}, // never longer than the normal interval
		{&tooSoonError{wait: 0}, 5 * time.Second},     // never a hot loop
	}
	for _, c := range cases {
		if got := nextReportWait(c.err); got != c.want {
			t.Errorf("%v: got %v want %v", c.err, got, c.want)
		}
	}
}

func TestTooSoonCarriesTheWait(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(429)
	}))
	defer srv.Close()
	err := (&Server{MonitorURL: srv.URL}).post(context.Background(), licenceRow{Key: "K"}, &Report{})
	var ts *tooSoonError
	if !errors.Is(err, errTooSoon) || !errors.As(err, &ts) || ts.wait != 120*time.Second {
		t.Fatalf("got %v", err)
	}
}

func TestKickReportNeverBlocks(t *testing.T) {
	(&Server{}).kickReport() // reporter not running: no channel, must not hang
	s := &Server{reportKick: make(chan struct{}, 1)}
	s.kickReport()
	s.kickReport() // a second kick while one is pending collapses into it
	s.kickReport()
	if len(s.reportKick) != 1 {
		t.Fatalf("pending kicks: %d", len(s.reportKick))
	}
}
