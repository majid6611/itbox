package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"it-platform/backend/internal/audit"
	"it-platform/backend/internal/docker"
)

type fakeRunner struct {
	mu        sync.Mutex
	running   bool
	started   []docker.SupportAccessSpec
	removed   int
	startFail error
}

func (f *fakeRunner) StartSupportAccess(_ context.Context, sp docker.SupportAccessSpec) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.startFail != nil {
		return f.startFail
	}
	f.started = append(f.started, sp)
	f.running = true
	return nil
}
func (f *fakeRunner) RemoveContainer(context.Context, string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed++
	f.running = false
	return nil
}
func (f *fakeRunner) ContainerRunning(context.Context, string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running
}

// vendor is a stand-in for the support receiver.
type vendor struct {
	t        *testing.T
	active   bool
	claimed  bool
	openCode int // status for /open when not 200
	tech     string
	retry    string
	calls    []string
}

func (v *vendor) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v.calls = append(v.calls, r.Method+" "+r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer KEY" || r.Header.Get("X-Install-Id") != "inst-1" {
			w.WriteHeader(401)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "POST /api/access/open":
			if v.openCode != 0 {
				if v.retry != "" {
					w.Header().Set("Retry-After", v.retry)
				}
				w.WriteHeader(v.openCode)
				return
			}
			v.active, v.claimed, v.tech = true, false, ""
			w.Write([]byte(`{"session_id":7,"code":"ABC-DEFG","expires_at":"2026-12-16T14:00:00Z","public_key":"ssh-ed25519 AAAA test","tunnel":{"user":"s7","secret":"sec","port":20003}}`))
		case "GET /api/access":
			json.NewEncoder(w).Encode(map[string]any{"active": v.active, "expires_at": "2026-12-16T14:00:00Z", "claimed": v.claimed, "session_id": 7, "technician": v.tech})
		case "POST /api/access/close":
			v.active = false
			w.Write([]byte(`{"ok":true}`))
		default:
			w.WriteHeader(404)
		}
	})
}

func newAccess(t *testing.T) (*Server, *fakeRunner, *vendor, licenceRow) {
	v := &vendor{t: t}
	ts := httptest.NewServer(v.handler())
	t.Cleanup(ts.Close)
	f := &fakeRunner{}
	return &Server{MonitorURL: ts.URL + "/", accessRun: f}, f, v, licenceRow{InstallID: "inst-1", Key: "KEY"}
}

func TestAccessOpenStartsHelperWithTheSessionLogin(t *testing.T) {
	s, f, _, l := newAccess(t)
	st, err := s.openAccess(context.Background(), l)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Active || st.Code != "ABC-DEFG" || st.ExpiresAt != "2026-12-16T14:00:00Z" {
		t.Errorf("status %+v", st)
	}
	if len(f.started) != 1 {
		t.Fatalf("helpers started: %d", len(f.started))
	}
	e := f.started[0].Env
	if !strings.HasSuffix(e["TUNNEL_URL"], "/tunnel/20003") || strings.Contains(e["TUNNEL_URL"], "//tunnel") ||
		e["TUNNEL_AUTH"] != "s7:sec" || e["TUNNEL_PORT"] != "20003" || e["PUBLIC_KEY"] != "ssh-ed25519 AAAA test" || e["EXPIRES_AT"] != "1797429600" {
		t.Errorf("helper env %v", e)
	}
	if f.started[0].Name != supportAccessName {
		t.Errorf("name %q", f.started[0].Name)
	}
}

func TestAccessCodeShownUntilClaimed(t *testing.T) {
	s, _, v, l := newAccess(t)
	s.openAccess(context.Background(), l)
	if st := s.accessStatus(context.Background(), l); !st.Active || st.Code != "ABC-DEFG" || st.Claimed {
		t.Errorf("before claim: %+v", st)
	}
	v.claimed = true
	if st := s.accessStatus(context.Background(), l); !st.Active || st.Code != "" || !st.Claimed {
		t.Errorf("after claim: %+v", st)
	}
}

func TestAccessNeedsALicence(t *testing.T) {
	s, f, v, _ := newAccess(t)
	if _, err := s.openAccess(context.Background(), licenceRow{}); err == nil {
		t.Error("opened without a licence")
	}
	off := &Server{MonitorURL: "off", accessRun: f}
	if _, err := off.openAccess(context.Background(), licenceRow{Key: "KEY"}); err == nil {
		t.Error("opened with support switched off")
	}
	if len(f.started) != 0 || len(v.calls) != 0 {
		t.Errorf("something started: %v %v", f.started, v.calls)
	}
}

func TestAccessStartFailureClosesTheVendorSession(t *testing.T) {
	s, f, v, l := newAccess(t)
	f.startFail = errors.New("no such image")
	_, err := s.openAccess(context.Background(), l)
	if err == nil || strings.Contains(err.Error(), "no such image") {
		t.Errorf("want a plain message, got %v", err)
	}
	if v.active {
		t.Error("the vendor session was left open")
	}
}

func TestAccessVendorRefusalsAreExplained(t *testing.T) {
	s, f, v, l := newAccess(t)
	v.openCode, v.retry = 429, "42"
	if _, err := s.openAccess(context.Background(), l); err == nil || !strings.Contains(err.Error(), "42 seconds") {
		t.Errorf("rate limit: %v", err)
	}
	v.openCode, v.retry = 403, "600"
	if _, err := s.openAccess(context.Background(), l); err == nil || !strings.Contains(err.Error(), "in use by another installation") {
		t.Errorf("busy: %v", err)
	}
	v.openCode = 401
	if _, err := s.openAccess(context.Background(), l); err == nil || !strings.Contains(err.Error(), "rejected the licence") {
		t.Errorf("rejected: %v", err)
	}
	if len(f.started) != 0 {
		t.Error("a helper started after a refusal")
	}
}

func TestAccessEndsWhenTheVendorSaysItIsOver(t *testing.T) {
	s, f, v, l := newAccess(t)
	s.openAccess(context.Background(), l)
	v.active = false // support closed it, it expired, or the licence was revoked
	s.watchAccess(context.Background(), l)
	if f.running {
		t.Error("the helper kept running after the vendor ended the session")
	}
	if s.code.get() != "" {
		t.Error("the code was kept")
	}
}

func TestAccessKeepsRunningWhenTheVendorIsUnreachable(t *testing.T) {
	s, f, _, l := newAccess(t)
	s.openAccess(context.Background(), l)
	s.MonitorURL = "http://127.0.0.1:1" // nothing there
	s.watchAccess(context.Background(), l)
	if !f.running {
		t.Error("a network blip ended a live session; the helper has its own expiry")
	}
	if st := s.accessStatus(context.Background(), l); !st.Active {
		t.Errorf("status while the vendor is unreachable: %+v", st)
	}
}

func TestAccessStopRemovesHelperAndTellsTheVendor(t *testing.T) {
	s, f, v, l := newAccess(t)
	s.openAccess(context.Background(), l)
	if err := s.endAccess(context.Background(), l, true); err != nil {
		t.Fatal(err)
	}
	if f.running || v.active || s.code.get() != "" {
		t.Errorf("running=%v vendorActive=%v code=%q", f.running, v.active, s.code.get())
	}
	if st := s.accessStatus(context.Background(), l); st.Active {
		t.Error("still active after stop")
	}
}

func TestAccessHelperGoneMeansNotActive(t *testing.T) {
	s, f, _, l := newAccess(t)
	s.openAccess(context.Background(), l)
	f.running = false // rebooted, or timed out
	if st := s.accessStatus(context.Background(), l); st.Active || st.Code != "" {
		t.Errorf("%+v", st)
	}
}

// connected collects what would go into the customer's activity log.
func connected(s *Server) *[]audit.Entry {
	var got []audit.Entry
	s.accessAudit = func(e audit.Entry) { got = append(got, e) }
	return &got
}

func TestAccessNamesTheTechnicianAndRecordsThemOnce(t *testing.T) {
	s, _, v, l := newAccess(t)
	got := connected(s)
	s.openAccess(context.Background(), l)
	s.watchAccess(context.Background(), l)
	if len(*got) != 0 {
		t.Fatalf("recorded before anyone connected: %+v", *got)
	}
	v.claimed, v.tech = true, "Sara Ahmadi"
	s.watchAccess(context.Background(), l)
	s.watchAccess(context.Background(), l)
	if st := s.accessStatus(context.Background(), l); st.Technician != "Sara Ahmadi" {
		t.Errorf("status %+v", st)
	}
	if len(*got) != 1 {
		t.Fatalf("entries: %+v", *got)
	}
	if e := (*got)[0]; e.Actor != "Sara Ahmadi" || e.ActorKind != "support" || e.Action != "support-connected" {
		t.Errorf("entry %+v", e)
	}
}

// Support may connect between two of the platform's checks, so the name is
// also collected whenever a session ends or is replaced.
func TestAccessRecordsATechnicianSeenOnlyAtTheEnd(t *testing.T) {
	for name, end := range map[string]func(*Server, *vendor, licenceRow){
		"support closed it": func(s *Server, v *vendor, l licenceRow) {
			v.active = false
			s.watchAccess(context.Background(), l)
		},
		"the admin stopped it": func(s *Server, _ *vendor, l licenceRow) { s.endAccess(context.Background(), l, true) },
		"the admin opened a new one": func(s *Server, _ *vendor, l licenceRow) {
			s.openAccess(context.Background(), l)
		},
	} {
		s, _, v, l := newAccess(t)
		got := connected(s)
		s.openAccess(context.Background(), l)
		v.claimed, v.tech = true, "Sara"
		end(s, v, l)
		if len(*got) != 1 || (*got)[0].Actor != "Sara" {
			t.Errorf("%s: %+v", name, *got)
		}
	}
}
