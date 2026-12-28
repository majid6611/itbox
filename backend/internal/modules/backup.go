package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
)

// BackupVolumes returns the full docker volume names (keyed by the
// compose volume key) a module opted in to backing up via its manifest's
// backup_volumes. Empty if the module is unknown or declares none.
func (m *Manager) BackupVolumes(moduleID string) map[string]string {
	manifest, ok := m.registry.Get(moduleID)
	if !ok {
		return nil
	}
	out := make(map[string]string, len(manifest.BackupVolumes))
	for _, key := range manifest.BackupVolumes {
		out[key] = m.VolumeName(moduleID, key)
	}
	return out
}

// InstalledIDs lists every module with an install record, whatever its
// status.
func (m *Manager) InstalledIDs(ctx context.Context) ([]string, error) {
	rows, err := m.db.Query(ctx, `SELECT module_id FROM installed_modules ORDER BY module_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return requiredFirst(ids, func(id string) []string {
		if manifest, ok := m.registry.Get(id); ok {
			return manifest.Requires
		}
		return nil
	}), rows.Err()
}

// RestoreModule holds the lifecycle lock while restoring data and starting
// the module from its saved configuration.
func (m *Manager) RestoreModule(ctx context.Context, moduleID string, restoreData func() error) (err error) {
	done, err := m.beginOp(moduleID)
	if err != nil {
		return err
	}
	defer done()

	// A restored row may still say "running". Do not let startup
	// reconciliation launch the module with incomplete data.
	var raw []byte
	var stopped bool
	if err := m.db.QueryRow(ctx, `WITH prior AS (
		SELECT module_id, status FROM installed_modules WHERE module_id=$1 FOR UPDATE
	)
	UPDATE installed_modules AS m SET status='installing',
		error_message=NULL, updated_at=now() FROM prior WHERE m.module_id=prior.module_id
		RETURNING m.config, prior.status='stopped'`, moduleID).Scan(&raw, &stopped); err != nil {
		return fmt.Errorf("start module restore: %w", err)
	}
	defer func() {
		if err != nil {
			m.markError(moduleID, err)
		}
	}()
	manifest, ok := m.registry.Get(moduleID)
	if !ok {
		return fmt.Errorf("unknown module %q", moduleID)
	}
	config := map[string]string{}
	if err := json.Unmarshal(raw, &config); err != nil {
		return fmt.Errorf("parse config: %w", err)
	}
	// Stop the module while its data is replaced. Otherwise the running
	// service keeps serving what it already had in memory (a restored user
	// stays missing until someone restarts it) and may write over the
	// files being restored. Volumes survive "down"; where nothing is
	// running (a fresh machine, with no module files yet) there is nothing to stop.
	if _, serr := os.Stat(m.projectDir(moduleID)); !stopped && serr == nil {
		engine, derr := m.DockerFor(ctx, moduleID)
		if derr == nil {
			derr = engine.ComposeDown(ctx, m.projectDir(moduleID), m.projectName(moduleID))
		}
		if derr != nil {
			log.Printf("restore %s: stop before restoring data: %v", moduleID, derr)
		}
	}
	if err := restoreData(); err != nil {
		return fmt.Errorf("restore data before starting module: %w", err)
	}
	return m.doInstall(ctx, moduleID, manifest, config, !stopped)
}

// ReloadSettings re-reads the settings NewManager cached at startup, for
// when the database changed underneath the running process (a restore).
func (m *Manager) ReloadSettings(ctx context.Context) error {
	var domain, theme string
	if err := m.db.QueryRow(ctx, `SELECT base_domain, theme FROM platform_settings WHERE id = true`).Scan(&domain, &theme); err != nil {
		return err
	}
	m.baseDomainMu.Lock()
	m.baseDomain = domain
	m.baseDomainMu.Unlock()
	m.themeMu.Lock()
	m.theme = theme
	m.themeMu.Unlock()
	return nil
}

// ProjectName is the docker compose project a module runs under.
func (m *Manager) ProjectName(moduleID string) string { return m.projectName(moduleID) }

// DataDir is where module files are rendered — on the host's data disk.
func (m *Manager) DataDir() string { return m.dataDir }
