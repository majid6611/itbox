package api

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"it-platform/backend/internal/modules"
)

// HealthCheck is one line of the "is everything OK?" report.
type HealthCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok, warn, bad
	Detail string `json:"detail"`
	// shared replaces Detail in a monitoring report, where Detail holds text
	// that may name people or things of this customer.
	shared string
}

// forReport is the check as the vendor may see it.
func (c HealthCheck) forReport() HealthCheck {
	if c.shared != "" {
		c.Detail = c.shared
	}
	return c
}

type HealthReportInput struct {
	SessionToken string `cookie:"itp_session"`
}

type HealthReportOutput struct {
	Body struct {
		Checks []HealthCheck `json:"checks"`
	}
}

// moduleHealth judges a module by what Docker says its containers are doing
// right now, not by the status we recorded at install — a crashed
// container still reads "running" in our own table.
func (s *Server) moduleHealth(ctx context.Context, id, name string) HealthCheck {
	ok, detail, err := s.Modules.Health(ctx, id)
	switch {
	case err != nil:
		return HealthCheck{Name: name, Status: "warn", Detail: "Couldn't check: " + err.Error(), shared: "Couldn't check"}
	case strings.HasPrefix(detail, modules.CantReach):
		return HealthCheck{Name: name, Status: "bad", Detail: detail, shared: "Its server can't be reached"}
	case !ok && detail == "no containers":
		return HealthCheck{Name: name, Status: "bad", Detail: "Not running"}
	case !ok:
		return HealthCheck{Name: name, Status: "bad", Detail: detail}
	}
	return HealthCheck{Name: name, Status: "ok", Detail: "Running"}
}

func (s *Server) diskHealth() HealthCheck {
	var st syscall.Statfs_t
	if err := syscall.Statfs(s.Modules.DataDir(), &st); err != nil {
		return HealthCheck{Name: "Disk space", Status: "warn", Detail: "Couldn't check: " + err.Error(), shared: "Couldn't check"}
	}
	total := float64(st.Blocks) * float64(st.Bsize)
	free := float64(st.Bavail) * float64(st.Bsize)
	if total == 0 {
		return HealthCheck{Name: "Disk space", Status: "warn", Detail: "Couldn't check"}
	}
	usedPct := (1 - free/total) * 100
	check := HealthCheck{Name: "Disk space", Status: "ok", Detail: fmt.Sprintf("%.0f%% used, %.1f GB free", usedPct, free/1e9)}
	switch {
	case usedPct >= 90:
		check.Status = "bad"
	case usedPct >= 80:
		check.Status = "warn"
	}
	return check
}

// backupTooOld is how old the newest backup may get, with automatic backups
// off, before the health check calls it bad rather than a warning.
const backupTooOld = 7 * 24 * time.Hour

func (s *Server) backupHealth(ctx context.Context) HealthCheck {
	cfg, err := s.getBackupConfig(ctx)
	if err != nil {
		return HealthCheck{Name: "Backup", Status: "warn", Detail: "Could not read backup settings"}
	}
	var status string
	var started time.Time
	_, saved, err := s.backupKey(ctx)
	if err != nil {
		return HealthCheck{Name: "Backup", Status: "warn", Detail: "Could not read backup settings"}
	}
	if !saved && !s.backupStorageMissing(ctx, cfg) {
		return HealthCheck{Name: "Backup", Status: "bad", Detail: "No backups are made until you save your backup key — open the Backup page"}
	}
	err = s.DB.QueryRow(ctx, `SELECT status, started_at FROM backup_runs WHERE kind = 'backup' ORDER BY started_at DESC LIMIT 1`).Scan(&status, &started)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			return HealthCheck{Name: "Backup", Status: "warn", Detail: "Could not read backup history"}
		}
		if s.backupStorageMissing(ctx, cfg) {
			return HealthCheck{Name: "Backup", Status: "warn", Detail: "No backup yet — install the Backup Storage module (or choose an AWS destination) to start automatic backups"}
		}
		return HealthCheck{Name: "Backup", Status: "warn", Detail: "No backup has ever run"}
	}
	age := time.Since(started)
	ago := fmt.Sprintf("%.0f hours ago", age.Hours())
	if age > 48*time.Hour {
		ago = fmt.Sprintf("%.0f days ago", age.Hours()/24)
	}
	switch {
	case status == "running":
		return HealthCheck{Name: "Backup", Status: "warn", Detail: "Backup in progress"}
	case status == "error":
		return HealthCheck{Name: "Backup", Status: "bad", Detail: "The last backup failed (" + ago + ")"}
	case cfg.Schedule == "off" && age > backupTooOld:
		return HealthCheck{Name: "Backup", Status: "bad", Detail: "Last backup " + ago + "; automatic backups are off"}
	case cfg.Schedule == "off":
		return HealthCheck{Name: "Backup", Status: "warn", Detail: "Last backup " + ago + "; automatic backups are off"}
	case age > 2*24*time.Hour && cfg.Schedule == "daily", age > 2*7*24*time.Hour:
		return HealthCheck{Name: "Backup", Status: "bad", Detail: "Last backup " + ago + " — overdue"}
	}
	detail := "Last backup " + ago
	if cfg.Destination == "local" {
		// The default destination lives on this very server: fine against a
		// mistake, no help if the machine or its disk is lost.
		detail += "; kept on this server — add an off-site copy (AWS or SFTP) to survive losing it"
	}
	return HealthCheck{Name: "Backup", Status: "ok", Detail: detail}
}

// healthChecks is the whole "is everything OK?" list: every module that is
// supposed to be running, then disk space and backup freshness. The page
// shows it, and the background watcher diffs it to write the system log.
func (s *Server) healthChecks(ctx context.Context) ([]HealthCheck, error) {
	var checks []HealthCheck
	statuses, err := s.Modules.ListStatuses(ctx)
	if err != nil {
		return nil, err
	}
	for _, st := range statuses {
		if st.Status == "not_installed" || st.Status == "stopped" {
			continue // not expected to be running
		}
		name := st.ModuleID
		if m, ok := s.Registry.Get(st.ModuleID); ok {
			name = m.Name
		}
		if st.Status == "installing" {
			checks = append(checks, HealthCheck{Name: name, Status: "warn", Detail: "Still installing"})
			continue
		}
		if st.Status == "error" {
			checks = append(checks, HealthCheck{Name: name, Status: "bad", Detail: "Install or start failed"})
			continue
		}
		checks = append(checks, s.moduleHealth(ctx, st.ModuleID, name))
	}
	if c, ok := s.vpnApprovalHealth(ctx); ok {
		checks = append(checks, c)
	}
	if c, ok := s.certificateHealth(ctx); ok {
		checks = append(checks, c)
	}
	if c, ok := s.adminPasswordHealth(ctx); ok {
		checks = append(checks, c)
	}
	return append(checks, s.diskHealth(), s.memoryHealth(), s.backupHealth(ctx)), nil
}

func registerHealthReport(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "health-report",
		Method:      "GET",
		Path:        "/api/health/report",
		Summary:     "Is everything OK? Installed modules' real container state, disk space and backup freshness",
	}, func(ctx context.Context, in *HealthReportInput) (*HealthReportOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		checks, err := s.healthChecks(ctx)
		if err != nil {
			return nil, internalError("list modules", err)
		}
		out := &HealthReportOutput{}
		out.Body.Checks = checks
		return out, nil
	})
}

// adminPasswordHealth flags an admin account still using a placeholder
// password (the one in .env.example). Only appears while it is true.
func (s *Server) adminPasswordHealth(ctx context.Context) (HealthCheck, bool) {
	if s.Auth == nil {
		return HealthCheck{}, false
	}
	if weak, err := s.Auth.UsesDefaultPassword(ctx); err == nil && weak {
		return HealthCheck{Name: "Admin password", Status: "bad", Detail: "An admin account still uses a default password — change it"}, true
	}
	return HealthCheck{}, false
}

// certificateHealth warns before an HTTPS certificate runs out. Only appears
// in HTTPS mode. Renewal is automatic, so a warning means it is failing.
// "Soon" is relative to the certificate's lifetime: a sixth of it (never more
// than 30 days) is a warning, a twentieth (never more than 7 days) is bad — so
// a 90-day certificate warns at 15 days, a 700-day local one at 30.
func (s *Server) certificateHealth(ctx context.Context) (HealthCheck, bool) {
	if f := s.Modules.LetsEncryptFailure(ctx); f != "" {
		return HealthCheck{Name: "HTTPS certificate", Status: "warn", Detail: "Let's Encrypt couldn't renew: " + f, shared: "Let's Encrypt couldn't renew"}, true
	}
	notAfter, lifetime, ok := s.Modules.CertExpiry()
	if !ok {
		return HealthCheck{}, false
	}
	left := time.Until(notAfter)
	warnAt := min(lifetime/6, 30*24*time.Hour)
	badAt := min(lifetime/20, 7*24*time.Hour)
	days := int(left.Hours() / 24)
	switch {
	case left < 0:
		return HealthCheck{Name: "HTTPS certificate", Status: "bad", Detail: "A certificate has expired — people see a security warning"}, true
	case left < badAt:
		return HealthCheck{Name: "HTTPS certificate", Status: "bad", Detail: fmt.Sprintf("A certificate expires in %d days and isn't renewing", days)}, true
	case left < warnAt:
		return HealthCheck{Name: "HTTPS certificate", Status: "warn", Detail: fmt.Sprintf("A certificate expires in %d days and isn't renewing", days)}, true
	}
	return HealthCheck{Name: "HTTPS certificate", Status: "ok", Detail: fmt.Sprintf("Valid for %d more days", days)}, true
}
