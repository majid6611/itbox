package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"it-platform/devices/internal/dbx"
	"it-platform/devices/internal/scan"
)

const (
	// A device that hasn't answered a scan for this long counts as offline.
	// The scanner runs every couple of minutes and a sleeping phone can miss
	// a pass, so one miss must not flip it.
	offlineAfter = 10 * time.Minute
	// An unknown device raises the alert only once it has stayed this long.
	// Phones using a private Wi-Fi address look "new" each time they join, and
	// a visitor walking past shouldn't page anyone.
	settleTime = 10 * time.Minute
	// The scanner is reported as not working when its file is older than this.
	staleAfter = 10 * time.Minute

	syncEvery = time.Minute
)

// PrivateMAC reports whether the address is a randomised one — the "locally
// administered" bit in the first byte, which is what phones set when they
// use a private Wi-Fi address.
func PrivateMAC(mac string) bool {
	if len(mac) < 2 {
		return false
	}
	var b byte
	if _, err := fmt.Sscanf(mac[:2], "%02x", &b); err != nil {
		return false
	}
	return b&0x02 != 0
}

// StartSync reads the scanner's file once a minute for as long as ctx lives.
func (s *Server) StartSync(ctx context.Context) {
	go func() {
		var last time.Time
		t := time.NewTicker(syncEvery)
		defer t.Stop()
		for {
			if r := scan.Read(s.ScanFile); r != nil && r.At.After(last) {
				last = r.At
				if err := s.Merge(ctx, r); err != nil {
					log.Printf("merge scan: %v", err)
					dbx.SystemLog("error", "Couldn't save the scan: %v", err)
				}
			}
			s.alertNew(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

// Merge records a scan: every device that answered is added or marked seen
// now. The very first scan on an empty list trusts everything it finds — the
// devices already in the office when the module is turned on — so the admin
// isn't handed a long list of "new" devices on day one.
func (s *Server) Merge(ctx context.Context, r *scan.Result) error {
	if len(r.Devices) == 0 {
		return nil
	}
	var n int
	if err := s.DB.QueryRow(ctx, `SELECT count(*) FROM network_devices`).Scan(&n); err != nil {
		return err
	}
	baseline := n == 0
	for _, d := range r.Devices {
		_, err := s.DB.Exec(ctx, `
			INSERT INTO network_devices (mac, ip, vendor, approved, alerted, first_seen, last_seen)
			VALUES ($1, $2, $3, $4, $4, $5, $5)
			ON CONFLICT (mac) DO UPDATE SET
				ip = EXCLUDED.ip,
				vendor = CASE WHEN EXCLUDED.vendor <> '' THEN EXCLUDED.vendor ELSE network_devices.vendor END,
				last_seen = EXCLUDED.last_seen`,
			d.MAC, d.IP, d.Vendor, baseline, r.At)
		if err != nil {
			return err
		}
	}
	return nil
}

// alertNew sends one alert for each unapproved device that has stayed long
// enough, and never again for the same device.
func (s *Server) alertNew(ctx context.Context) {
	rows, err := s.DB.Query(ctx, `
		SELECT id, mac, ip, vendor FROM network_devices
		WHERE NOT approved AND NOT alerted
		  AND last_seen >= now() - $1::interval
		  AND last_seen - first_seen >= $2::interval`,
		fmt.Sprintf("%d seconds", int(offlineAfter.Seconds())), fmt.Sprintf("%d seconds", int(settleTime.Seconds())))
	if err != nil {
		return
	}
	type found struct {
		id              int
		mac, ip, vendor string
	}
	var list []found
	for rows.Next() {
		var f found
		if rows.Scan(&f.id, &f.mac, &f.ip, &f.vendor) == nil {
			list = append(list, f)
		}
	}
	rows.Close()
	for _, f := range list {
		what := f.vendor
		if what == "" {
			what = "unknown maker"
			if PrivateMAC(f.mac) {
				what = "private Wi-Fi address — likely a phone"
			}
		}
		msg := fmt.Sprintf("New device on the office network: %s (%s, %s). Open Network devices to approve or investigate it.", f.ip, f.mac, what)
		dbx.SystemLog("warn", "%s", msg)
		// Marked as alerted even if no webhook is set: the page shows it.
		if _, err := s.DB.Exec(ctx, `UPDATE network_devices SET alerted = true WHERE id = $1`, f.id); err != nil {
			continue
		}
		s.postAlert(ctx, msg)
	}
}

// postAlert sends text to the alert address the admin set in Settings, in
// the same shape the platform itself uses (read by Slack, Mattermost, Teams
// and Discord alike). A failure is only logged.
func (s *Server) postAlert(ctx context.Context, text string) {
	var hook string
	if err := s.DB.QueryRow(ctx, `SELECT alert_webhook FROM platform_settings WHERE id = true`).Scan(&hook); err != nil || strings.TrimSpace(hook) == "" {
		return
	}
	body, _ := json.Marshal(map[string]string{"text": text, "content": text})
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		dbx.SystemLog("warn", "Couldn't send the new-device alert: %v", err)
		return
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode >= 300 {
		dbx.SystemLog("warn", "The alert address answered %s", resp.Status)
	}
}
