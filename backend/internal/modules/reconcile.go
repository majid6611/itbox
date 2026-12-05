package modules

import (
	"context"
	"sort"

	"it-platform/backend/internal/syslog"
)

// FailInterruptedInstalls marks every module still recorded as "installing"
// as failed. An install only runs inside this process, so at start-up none is
// really in progress: the platform was restarted (or the server rebooted, or
// ran out of disk or memory) while it was working, and nothing would ever
// move the module off "installing". As an error it shows a reason and the
// Retry button. Run once at start-up, before anything new can begin.
func (m *Manager) FailInterruptedInstalls(ctx context.Context) {
	tag, err := m.db.Exec(ctx, `
		UPDATE installed_modules
		SET status = 'error', updated_at = now(),
		    error_message = 'The install was interrupted — the platform or the server restarted while it was running. Check the server has enough free disk space and memory, then try again.'
		WHERE status = 'installing'`)
	if err != nil {
		syslog.Error("platform", "Couldn't check for interrupted installs: %v", err)
		return
	}
	if n := tag.RowsAffected(); n > 0 {
		syslog.Warn("platform", "%d module install(s) were interrupted by a restart and are marked as failed — retry them from the Module Store", n)
	}
}

// ReconcileRunning brings back every module that is switched on (saved status
// "running") but whose containers aren't up — after a server reboot, a Docker
// restart, or a stray `docker stop`. Docker's own restart policy covers a
// container that crashed while Docker kept running; it doesn't cover a module
// that never came back because it started before Postgres or the directory
// was reachable, or one that was stopped by hand. Run once at start-up; the
// outcome is written to the system log. A module that won't start is left
// for the health check to report — it isn't retried in a loop.
func (m *Manager) ReconcileRunning(ctx context.Context) {
	rows, err := m.db.Query(ctx, `SELECT module_id FROM installed_modules WHERE status = 'running'`)
	if err != nil {
		syslog.Error("platform", "Couldn't check which modules should be running: %v", err)
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()

	reconcile(ctx, ids,
		func(id string) (bool, error) { ok, _, err := m.Health(ctx, id); return ok, err },
		func(id string) error { return m.Enable(ctx, id) },
		func(id string) string {
			if man, ok := m.registry.Get(id); ok {
				return man.Name
			}
			return id
		})
}

// startFirst are modules others depend on, so they go up first: the
// directory (everyone logs in through it) before the feature modules.
var startFirst = map[string]bool{"ldap-openldap": true}

// reconcile starts, one at a time, each module in ids that isn't healthy.
// One at a time on purpose: bringing a dozen containers up at once on a small
// server is how it runs out of memory.
func reconcile(ctx context.Context, ids []string, healthy func(string) (bool, error), start func(string) error, name func(string) string) {
	sort.SliceStable(ids, func(i, j int) bool { return startFirst[ids[i]] && !startFirst[ids[j]] })
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		ok, err := healthy(id)
		if err != nil || ok {
			continue // can't tell, or already fine: leave it alone
		}
		if err := start(id); err != nil {
			syslog.Error(id, "%s didn't come back after the server started: %v", name(id), err)
			continue
		}
		syslog.Info(id, "%s was down and has been started again", name(id))
	}
}
