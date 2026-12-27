package api

import (
	"context"
	"fmt"
	"time"

	"it-platform/backend/internal/syslog"
)

const healthWatchEvery = time.Minute

// startHealthWatch checks the health list once a minute and writes the
// system log when something changes: a module going down, coming back, disk
// or backups turning bad. Only changes are written — a module that stays
// down is one entry, not one a minute. Nothing else records a crash, since
// health is otherwise only looked at when someone opens the report.
func (s *Server) startHealthWatch(ctx context.Context) {
	if s.Modules == nil {
		return // nothing to watch (tests build a Server without modules)
	}
	go func() {
		last := map[string]string{} // check name -> status
		t := time.NewTicker(healthWatchEvery)
		defer t.Stop()
		for {
			s.watchOnce(ctx, last)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

func (s *Server) watchOnce(ctx context.Context, last map[string]string) {
	checks, err := s.healthChecks(ctx)
	if err != nil {
		return
	}
	if msgs := logChanges(checks, last); len(msgs) > 0 {
		s.sendAlert(ctx, msgs...)
		s.kickReport() // support sees a problem or a recovery within a minute, not at the next 5-minute report
	}
}

// logChanges writes the system log for checks whose status differs from the
// last time they were seen, and returns the same changes as short messages
// for the alert webhook (problems, and recoveries after a "bad").
func logChanges(checks []HealthCheck, last map[string]string) []string {
	var alerts []string
	for _, c := range checks {
		prev, seen := last[c.Name]
		last[c.Name] = c.Status
		if seen && prev == c.Status {
			continue
		}
		switch {
		case c.Status == "bad":
			syslog.Error("platform", "%s: %s", c.Name, c.Detail)
			alerts = append(alerts, fmt.Sprintf("PROBLEM — %s: %s", c.Name, c.Detail))
		case c.Status == "warn" && c.Detail != "Still installing":
			syslog.Warn("platform", "%s: %s", c.Name, c.Detail)
			alerts = append(alerts, fmt.Sprintf("Warning — %s: %s", c.Name, c.Detail))
		case c.Status == "ok" && prev == "bad":
			syslog.Info("platform", "%s is back to normal", c.Name)
			alerts = append(alerts, fmt.Sprintf("Recovered — %s is back to normal", c.Name))
		}
	}
	return alerts
}

// RecoverModules checks immediately and waits between completed passes.
// Recovery and platform restore must never operate on the same containers.
func (s *Server) RecoverModules(ctx context.Context) {
	// Once per start: new platform files may hold newer modules.
	s.recoveryMu.Lock()
	s.Modules.ApplyCatalog(ctx)
	s.recoveryMu.Unlock()
	for ctx.Err() == nil {
		if s.recoveryMu.TryLock() {
			s.Modules.ReconcileRunning(ctx)
			s.recoveryMu.Unlock()
		}
		if !waitForRetry(ctx, 5*time.Minute) {
			return
		}
	}
}
