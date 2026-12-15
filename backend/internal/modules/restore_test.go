package modules

import (
	"errors"
	"strings"
	"testing"

	"it-platform/backend/internal/db"
	"it-platform/backend/internal/testdb"
)

func TestFailedVolumeRestoreBlocksStartup(t *testing.T) {
	ctx, pool := t.Context(), testdb.New(t)
	if err := db.Migrate(ctx, pool, "", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO installed_modules(module_id,status) VALUES ('wiki','running')"); err != nil {
		t.Fatal(err)
	}
	m := &Manager{db: pool, registry: &Registry{byID: map[string]*Manifest{"wiki": {ID: "wiki"}}}}
	failure := errors.New("incomplete archive")
	err := m.RestoreModule(ctx, "wiki", func() error {
		state, _, err := m.GetInstalled(ctx, "wiki")
		if err != nil || state.Status != "installing" {
			t.Fatalf("unexpected restore state: %+v %v", state, err)
		}
		if done, err := m.beginOp("wiki"); err == nil {
			done()
			t.Fatal("concurrent lifecycle operation allowed")
		}
		return failure
	})
	if !errors.Is(err, failure) {
		t.Fatalf("expected restore error, got %v", err)
	}
	state, _, err := m.GetInstalled(ctx, "wiki")
	if err != nil || state.Status != "error" || state.ErrorMessage == nil || !strings.Contains(*state.ErrorMessage, failure.Error()) {
		t.Fatalf("expected failed module with cause: %+v %v", state, err)
	}
}
