package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"it-platform/backend/internal/syslog"
)

// An alert is one short text POSTed to a webhook URL the admin sets in
// Settings. The body carries the text under both "text" (Slack, Mattermost,
// Teams) and "content" (Discord), so the common chat tools all accept it
// without the admin choosing a format.

func (s *Server) alertWebhook(ctx context.Context) string {
	var u string
	if err := s.DB.QueryRow(ctx, `SELECT alert_webhook FROM platform_settings WHERE id = true`).Scan(&u); err != nil {
		return ""
	}
	return u
}

// sendAlert posts msgs (one POST, one per line) to the alert webhook, if any.
// A failure is only logged — alerting must never break what it reports on.
func (s *Server) sendAlert(ctx context.Context, msgs ...string) {
	hook := s.alertWebhook(ctx)
	if hook == "" || len(msgs) == 0 {
		return
	}
	host := s.Modules.BaseDomain()
	if err := postWebhook(ctx, hook, fmt.Sprintf("[%s] %s", host, strings.Join(msgs, "\n"))); err != nil {
		syslog.Warn("platform", "Couldn't send an alert to the webhook: %v", err)
	}
}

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
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("webhook answered %s", resp.Status)
	}
	return nil
}

// validWebhook accepts empty (off) or an http(s) URL.
func validWebhook(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("the alert address must be a full http:// or https:// link")
	}
	return nil
}
