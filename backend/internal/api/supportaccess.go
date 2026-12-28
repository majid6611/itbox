package api

// Support access: the admin lets the vendor's support team into this server
// for a while. The vendor receiver issues a one-time code and a tunnel login;
// a helper container (support-access/) connects OUT to the vendor's relay and
// offers an SSH server only the session's key can open. Nothing is stored in
// the database and nothing restarts by itself: the session lives exactly as
// long as the helper container, which ends at the session's expiry.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"it-platform/backend/internal/audit"
	"it-platform/backend/internal/docker"
	"it-platform/backend/internal/syslog"
	"it-platform/backend/internal/version"
)

const (
	supportAccessName  = "itplatform-support-access"
	accessWatchEvery   = 20 * time.Second
	supportAccessImage = "majidphp/itbox-support-access"
)

// accessRunner is the part of Docker this feature uses (faked in tests).
type accessRunner interface {
	StartSupportAccess(ctx context.Context, sp docker.SupportAccessSpec) error
	RemoveContainer(ctx context.Context, name string) error
	ContainerRunning(ctx context.Context, name string) bool
}

func (s *Server) accessRunner() accessRunner {
	if s.accessRun != nil {
		return s.accessRun
	}
	return s.Docker
}

func accessImage() string {
	if v := os.Getenv("SUPPORT_ACCESS_IMAGE"); v != "" {
		return v
	}
	return supportAccessImage + ":" + version.Version
}

// accessMemory is what the platform knows about the live session. The code is
// kept only here, never in the database.
type accessMemory struct {
	mu    sync.Mutex
	code  string
	noted int64 // the session whose technician is already in the log
}

// note reports whether this session still needs recording, and marks it.
func (m *accessMemory) note(session int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.noted == session {
		return false
	}
	m.noted = session
	return true
}

func (m *accessMemory) set(c string) { m.mu.Lock(); m.code = c; m.mu.Unlock() }
func (m *accessMemory) get() string  { m.mu.Lock(); defer m.mu.Unlock(); return m.code }

// ---- talking to the vendor ----

type vendorSession struct {
	SessionID int64  `json:"session_id"`
	Code      string `json:"code"`
	ExpiresAt string `json:"expires_at"`
	PublicKey string `json:"public_key"`
	Tunnel    struct {
		User   string `json:"user"`
		Secret string `json:"secret"`
		Port   int    `json:"port"`
	} `json:"tunnel"`
}

type vendorState struct {
	Active     bool   `json:"active"`
	ExpiresAt  string `json:"expires_at"`
	Claimed    bool   `json:"claimed"`
	SessionID  int64  `json:"session_id"`
	Technician string `json:"technician"` // set once someone has used the code
}

// accessCall makes one call to the vendor's access endpoints and turns its
// answers into messages an admin can act on.
func (s *Server) accessCall(ctx context.Context, l licenceRow, method, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(s.MonitorURL, "/")+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+l.Key)
	req.Header.Set("X-Install-Id", l.InstallID)
	resp, err := reportClient.Do(req)
	if err != nil {
		return fmt.Errorf("couldn't reach the support server: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		secs, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		if secs > 0 {
			return fmt.Errorf("You opened support access a moment ago. Try again in %d seconds.", secs)
		}
		return errors.New("Too many support sessions today. Try again tomorrow or contact support.")
	case resp.StatusCode == http.StatusForbidden:
		return busyFrom(resp)
	case resp.StatusCode == http.StatusUnauthorized:
		return errors.New("the support server rejected the licence")
	case resp.StatusCode/100 != 2:
		return fmt.Errorf("the support server answered %d", resp.StatusCode)
	}
	if out != nil {
		return json.Unmarshal(body, out)
	}
	return nil
}

// ---- the session ----

// AccessStatus is what the Settings page shows.
type AccessStatus struct {
	Available bool   `json:"available"` // a licence and a support address exist
	Active    bool   `json:"active"`
	ExpiresAt string `json:"expires_at"`
	Code      string `json:"code"` // shown until support has used it
	Claimed   bool   `json:"claimed"`
	// Technician is the person at the vendor who used the code.
	Technician string `json:"technician"`
}

// askVendor reads the session's state. Whoever it names is put in the activity
// log, once, including for a session that has already ended.
func (s *Server) askVendor(ctx context.Context, l licenceRow) (vendorState, error) {
	var v vendorState
	err := s.accessCall(ctx, l, "GET", "/api/access", &v)
	if err == nil && v.Technician != "" && s.code.note(v.SessionID) {
		record := s.Audit.Record
		if s.accessAudit != nil {
			record = s.accessAudit
		}
		record(audit.Entry{Actor: v.Technician, ActorKind: "support", Action: "support-connected", Status: 200, Detail: "used the support code for this server"})
		syslog.Info("support", "%s from support connected", v.Technician)
	}
	return v, err
}

func (s *Server) accessAvailable(l licenceRow) bool {
	return licenceValid(l.Key) && s.MonitorURL != "" && s.MonitorURL != "off"
}

func (s *Server) accessStatus(ctx context.Context, l licenceRow) AccessStatus {
	st := AccessStatus{Available: s.accessAvailable(l)}
	if !st.Available || !s.accessRunner().ContainerRunning(ctx, supportAccessName) {
		s.code.set("")
		return st
	}
	st.Active = true
	if v, err := s.askVendor(ctx, l); err == nil {
		if !v.Active { // the vendor says it is over: do not leave the door open
			s.endAccess(ctx, l, false)
			st.Active = false
			return st
		}
		st.ExpiresAt, st.Claimed, st.Technician = v.ExpiresAt, v.Claimed, v.Technician
	}
	if !st.Claimed {
		st.Code = s.code.get()
	}
	return st
}

func (s *Server) openAccess(ctx context.Context, l licenceRow) (AccessStatus, error) {
	if !s.accessAvailable(l) {
		return AccessStatus{}, errors.New("Support access needs a licence. Enter your licence key in About first.")
	}
	run := s.accessRunner()
	if run.ContainerRunning(ctx, supportAccessName) {
		_, _ = s.askVendor(ctx, l) // the session about to be replaced may have been used
	}
	var v vendorSession
	if err := s.accessCall(ctx, l, "POST", "/api/access/open", &v); err != nil {
		return AccessStatus{}, err
	}
	exp, err := time.Parse("2006-01-02T15:04:05Z", v.ExpiresAt)
	if err != nil || v.Tunnel.Port == 0 {
		_ = s.accessCall(ctx, l, "POST", "/api/access/close", nil)
		return AccessStatus{}, errors.New("the support server sent an unexpected answer")
	}
	_ = run.RemoveContainer(ctx, supportAccessName) // opening again replaces a live session
	err = run.StartSupportAccess(ctx, docker.SupportAccessSpec{
		Name: supportAccessName, Image: accessImage(),
		Env: map[string]string{
			"TUNNEL_URL":  fmt.Sprintf("%s/tunnel/%d", strings.TrimRight(s.MonitorURL, "/"), v.Tunnel.Port),
			"TUNNEL_AUTH": v.Tunnel.User + ":" + v.Tunnel.Secret,
			"TUNNEL_PORT": strconv.Itoa(v.Tunnel.Port),
			"PUBLIC_KEY":  v.PublicKey,
			"EXPIRES_AT":  strconv.FormatInt(exp.Unix(), 10),
		},
	})
	if err != nil {
		_ = s.accessCall(ctx, l, "POST", "/api/access/close", nil) // do not leave an unused session open at the vendor
		syslog.Warn("support", "Could not start support access: %v", err)
		return AccessStatus{}, errors.New("Could not start support access on this server. Try again, or send the support file instead.")
	}
	s.code.set(v.Code)
	syslog.Info("support", "Support access allowed until %s", v.ExpiresAt)
	return AccessStatus{Available: true, Active: true, ExpiresAt: v.ExpiresAt, Code: v.Code}, nil
}

// endAccess removes the helper (that closes the tunnel at once) and tells the
// vendor, best effort: the vendor's own timer ends the session anyway.
func (s *Server) endAccess(ctx context.Context, l licenceRow, tellVendor bool) error {
	err := s.accessRunner().RemoveContainer(ctx, supportAccessName)
	s.code.set("")
	if tellVendor && s.accessAvailable(l) {
		_, _ = s.askVendor(ctx, l) // last chance to learn who was on it
		_ = s.accessCall(ctx, l, "POST", "/api/access/close", nil)
	}
	syslog.Info("support", "Support access ended")
	return err
}

// watchAccess ends the helper when the vendor says the session is over (support
// closed it, it expired, or the licence was revoked).
func (s *Server) watchAccessOnce(ctx context.Context) {
	if l, err := s.getLicence(ctx); err == nil {
		s.watchAccess(ctx, l)
	}
}

func (s *Server) watchAccess(ctx context.Context, l licenceRow) {
	if !s.accessAvailable(l) {
		return
	}
	if !s.accessRunner().ContainerRunning(ctx, supportAccessName) {
		s.code.set("")
		return
	}
	if v, err := s.askVendor(ctx, l); err == nil && !v.Active {
		_ = s.endAccess(ctx, l, false)
	}
}

func (s *Server) startAccessWatch(ctx context.Context) {
	if s.DB == nil || (s.Docker == nil && s.accessRun == nil) {
		return
	}
	go func() {
		for waitForRetry(ctx, accessWatchEvery) {
			s.watchAccessOnce(ctx)
		}
	}()
}

// ---- admin endpoints ----

type AccessOutput struct{ Body AccessStatus }

type AccessActionInput struct {
	SessionToken string `cookie:"itp_session"`
	ClientIP     string `header:"X-Real-IP"`
}

func registerSupportAccess(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "support-access-status", Method: "GET", Path: "/api/support/access",
		Summary: "Whether support is allowed into this server right now",
	}, func(ctx context.Context, in *AccessActionInput) (*AccessOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		l, err := s.getLicence(ctx)
		if err != nil {
			return nil, internalError("read licence", err)
		}
		return &AccessOutput{Body: s.accessStatus(ctx, l)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "support-access-allow", Method: "POST", Path: "/api/support/access",
		Summary: "Allow support into this server for a while",
	}, func(ctx context.Context, in *AccessActionInput) (*AccessOutput, error) {
		email, err := s.requireAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		l, err := s.getLicence(ctx)
		if err != nil {
			return nil, internalError("read licence", err)
		}
		st, err := s.openAccess(ctx, l)
		if err != nil {
			return nil, huma.Error502BadGateway(err.Error())
		}
		s.Audit.Record(audit.Entry{Actor: email, ActorKind: "admin", Action: "allow-support-access", IP: in.ClientIP, Status: 200, Detail: "until " + st.ExpiresAt})
		return &AccessOutput{Body: st}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "support-access-stop", Method: "DELETE", Path: "/api/support/access",
		Summary: "End support access now",
	}, func(ctx context.Context, in *AccessActionInput) (*AccessOutput, error) {
		email, err := s.requireAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		l, err := s.getLicence(ctx)
		if err != nil {
			return nil, internalError("read licence", err)
		}
		if err := s.endAccess(ctx, l, true); err != nil {
			return nil, internalError("stop support access", err)
		}
		s.Audit.Record(audit.Entry{Actor: email, ActorKind: "admin", Action: "stop-support-access", IP: in.ClientIP, Status: 200})
		return &AccessOutput{Body: AccessStatus{Available: s.accessAvailable(l)}}, nil
	})
}
