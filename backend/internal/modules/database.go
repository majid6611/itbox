package modules

import (
	"context"
	"fmt"

	"it-platform/backend/internal/moduledb"
)

// databaseFor returns the database address a module is given. A module whose
// manifest says what it needs gets its own limited login, after the platform
// has applied its migrations. One without (an older version, e.g. after a
// rollback) keeps the platform's own.
func (m *Manager) databaseFor(ctx context.Context, moduleID string, manifest *Manifest) (string, error) {
	if manifest.Database == nil {
		return m.databaseURL, nil
	}
	if err := moduledb.Migrate(ctx, m.db, manifest.Dir); err != nil {
		return "", err
	}
	if err := m.SyncDatabaseAccess(ctx); err != nil {
		return "", err
	}
	return moduledb.URL(m.databaseURL, moduleID)
}

// SyncDatabaseAccess sets every installed module's database permissions. All
// of them, because one module may use another's tables, in either install
// order, and a restored database has none left.
func (m *Manager) SyncDatabaseAccess(ctx context.Context) error {
	ids, err := m.InstalledIDs(ctx)
	if err != nil {
		return fmt.Errorf("list installed modules: %w", err)
	}
	var list []moduledb.Module
	for _, id := range ids {
		if manifest, ok := m.registry.Get(id); ok && manifest.Database != nil {
			list = append(list, moduledb.Module{ID: id, Access: *manifest.Database})
		}
	}
	return moduledb.Sync(ctx, m.db, m.databaseURL, list)
}
