package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"time"
)

const alertEvery = time.Minute

// seededMarker is the alert_state row that says alerting has started, so that
// switching alerts on does not announce every client that is already down.
const seededMarker = "_seeded"

// postWebhook sends text to a Slack- or Discord-style webhook (the same
// message shape the platform's own alert webhook uses).
func postWebhook(ctx context.Context, hook, text string) error {
	body, _ := json.Marshal(map[string]string{"text": text, "content": text})
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("webhook answered %s", resp.Status)
	}
	return nil
}

func validWebhook(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// startAlerts runs the alert checker once a minute when a webhook is set.
func (s *Server) startAlerts() {
	if s.alertHook == "" {
		return
	}
	if !validWebhook(s.alertHook) {
		log.Printf("ALERT_WEBHOOK_URL is not a full http(s) link; alerts are off")
		s.alertHook = ""
		return
	}
	hook := s.alertHook
	s.send = func(ctx context.Context, text string) error { return postWebhook(ctx, hook, text) }
	go func() {
		for {
			if err := s.checkAlerts(context.Background()); err != nil {
				log.Printf("alert check: %v", err)
			}
			time.Sleep(alertEvery)
		}
	}()
}

// checkAlerts tells the webhook about changes since the last check: an
// install turning bad or offline, and one that was down becoming healthy
// again. Nothing repeats while an install stays down. If a message cannot be
// delivered its state is not recorded, so the next check tries again.
func (s *Server) checkAlerts(ctx context.Context) error {
	if s.send == nil {
		return nil
	}
	installs, err := s.st.Installs("", s.now())
	if err != nil {
		return err
	}
	states, err := s.st.AlertStates()
	if err != nil {
		return err
	}
	_, seeded := states[seededMarker]
	for _, x := range installs {
		o := s.summarise(x)
		kind := "ignored" // replaced and revoked installs are not announced
		switch o.Status {
		case "bad", "offline":
			kind = "problem"
		case "ok", "warn":
			kind = "fine"
		}
		prev := states[x.InstallID]
		var msg string
		switch {
		case !seeded: // first run: learn the current state without announcing it
		case kind == "problem" && prev != "problem":
			msg = fmt.Sprintf("🔴 %s is %s: %s", x.Customer, o.Status, o.Reason)
		case kind == "fine" && prev == "problem":
			msg = fmt.Sprintf("✅ %s is healthy again", x.Customer)
		}
		if msg != "" {
			if err := s.send(ctx, msg); err != nil {
				return fmt.Errorf("send alert: %w", err)
			}
		}
		if prev != kind {
			if err := s.st.SetAlertState(x.InstallID, kind); err != nil {
				return err
			}
		}
	}
	if !seeded {
		return s.st.SetAlertState(seededMarker, "yes")
	}
	return nil
}

func (s *Server) alertsStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"configured": s.send != nil})
}

func (s *Server) alertsTest(w http.ResponseWriter, r *http.Request) {
	if s.send == nil {
		fail(w, http.StatusBadRequest, "no alert webhook is set on the server")
		return
	}
	if err := s.send(r.Context(), "Test alert from the ITBox support dashboard. If you can read this, alerts work."); err != nil {
		fail(w, http.StatusBadGateway, "the webhook did not accept it: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
