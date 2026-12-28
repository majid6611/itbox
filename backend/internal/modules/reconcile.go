package modules

import (
	"context"
	"errors"
	"sort"
	"time"

	"it-platform/backend/internal/docker"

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
// was reachable. Do not restart services which are still starting up.
func (m *Manager) ReconcileRunning(ctx context.Context) {
	rows, err := m.db.Query(ctx, `SELECT module_id FROM installed_modules WHERE status = 'running' ORDER BY module_id`)
	if err != nil {
		syslog.Error("platform", "Couldn't check which modules should be running: %v", err)
		return
	}
	var ids []string
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			syslog.Error("platform", "Couldn't read module status: %v", err)
			return
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		syslog.Error("platform", "Couldn't finish reading module status: %v", err)
		return
	}
	// Exhausting pgx rows releases the connection before starting Docker.

	reconcile(ctx, ids,
		func(id string) (bool, error) {
			check, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			engine, err := m.DockerFor(check, id)
			if err != nil {
				return false, err
			}
			containers, err := engine.ProjectContainers(check, m.projectName(id))
			return !needsRecovery(containers), err
		},
		func(id string) error { return m.recoverModule(ctx, id) },
		func(id string) string {
			if man, ok := m.registry.Get(id); ok {
				return man.Name
			}
			return id
		})
}

// Docker handles restart policies. Leave paused, restarting and running
// containers alone, including slow health checks and completed setup jobs.
func needsRecovery(containers []docker.ContainerState) bool {
	down := len(containers) == 0
	for _, c := range containers {
		switch c.State {
		case "paused", "restarting", "removing":
			return false
		case "running":
			if c.Health == "starting" {
				return false
			}
		case "created", "dead":
			down = true
		case "exited":
			if !c.OneShot || c.ExitCode != 0 {
				down = true
			}
		}
	}
	return down
}

var errRecoverySkipped = errors.New("module no longer needs recovery")

func (m *Manager) recoverModule(ctx context.Context, id string) error {
	done, err := m.beginOp(id)
	if err != nil {
		return errRecoverySkipped
	}
	defer done()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	// An administrator may have disabled or uninstalled it since the scan.
	st, ok, err := m.GetInstalled(ctx, id)
	if err != nil {
		return err
	}
	if !ok || st.Status != "running" {
		return errRecoverySkipped
	}
	return m.enableLocked(ctx, id)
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
		if ctx.Err() != nil {
			return
		}
		if err := start(id); err != nil {
			if errors.Is(err, errRecoverySkipped) || ctx.Err() != nil {
				continue
			}
			syslog.Error(id, "Couldn't restart %s: %v", name(id), err)
			continue
		}
		syslog.Info(id, "%s was down and has been started again", name(id))
	}
}
