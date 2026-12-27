package modules

import (
	"context"

	"it-platform/backend/internal/db"
	"it-platform/backend/internal/syslog"
)

// ApplyCatalog brings installed modules up to the files now on the server.
// Updating the platform brings newer module files with it, and without this a
// running module would stay on its old version. Run once at start.
func (m *Manager) ApplyCatalog(ctx context.Context) {
	ids, err := m.InstalledIDs(ctx)
	if err != nil {
		syslog.Error("platform", "Couldn't check the modules for new versions: %v", err)
		return
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		manifest, ok := m.registry.Get(id)
		status, installed, err := m.GetInstalled(ctx, id)
		if !ok || err != nil || !installed || !behind(status, manifest) {
			continue
		}
		if err := m.applyNewer(ctx, manifest, status); err != nil {
			syslog.Error(id, "Couldn't update %s to %s: %v", manifest.Name, manifest.Version, err)
		}
	}
}

// behind reports whether the module was set up from an older version than the
// files now hold. One with an error is left for the admin.
func behind(status Status, manifest *Manifest) bool {
	was := status.Config["MODULE_VERSION"]
	return (status.Status == "running" || status.Status == "stopped") &&
		was != "" && compareVersions(manifest.Version, was) > 0
}

// applyNewer takes the same safety copies as a Module Store update first.
func (m *Manager) applyNewer(ctx context.Context, manifest *Manifest, status Status) error {
	done, err := m.beginOp(manifest.ID)
	if err != nil {
		return nil // being worked on already
	}
	defer done()
	ctx, cancel := context.WithTimeout(ctx, healthTimeout(manifest)+updateHealthTimeout)
	defer cancel()
	if manifest.NeedsDatabase {
		if _, err := db.Snapshot(ctx, m.databaseURL, m.SnapshotDir, "before-update-"+manifest.ID); err != nil {
			return err
		}
	}
	if err := m.snapshotVolumes(ctx, manifest.ID); err != nil {
		return err
	}
	start := status.Status == "running"
	if err := m.doInstall(ctx, manifest.ID, manifest, status.Config, start); err != nil {
		m.markError(manifest.ID, err)
		return err
	}
	syslog.Info(manifest.ID, "Updated to version %s", manifest.Version)
	if start {
		m.refreshHosts(manifest.ID)
	}
	return nil
}
