package api

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"it-platform/backend/internal/db"
	"it-platform/backend/internal/testdb"
)

func TestTransferExclusionAndShutdown(t *testing.T) {
	ctx, pool := t.Context(), testdb.New(t)
	if err := db.Migrate(ctx, pool, "", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	workers, stop := context.WithCancel(ctx)
	defer stop()
	s := &Server{DB: pool, workers: workers}
	req, disconnect := context.WithCancel(ctx)
	defer disconnect()
	entered := make(chan struct{})
	if err := s.startRun(req, "backup", func(ctx context.Context) error {
		close(entered)
		<-ctx.Done()
		return errors.New(strings.Repeat("a", 1999) + "é")
	}); err != nil {
		t.Fatal(err)
	}
	disconnect()
	<-entered
	if _, err := pool.Exec(ctx, "UPDATE backup_runs SET started_at=now()-interval '13 hours'"); err != nil {
		t.Fatal(err)
	}
	check := func(err error, want int) {
		t.Helper()
		var status huma.StatusError
		if !errors.As(err, &status) || status.GetStatus() != want {
			t.Fatalf("expected %d, got %v", want, err)
		}
	}
	check(s.startRun(ctx, "restore", func(context.Context) error { return nil }), 409)
	_, err := s.reserveRun()
	check(err, 409)
	stop()
	wait, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := s.WaitForTransfers(wait); err != nil {
		t.Fatal(err)
	}
	_, err = s.reserveRun()
	check(err, 503)
	var finished int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM backup_runs WHERE status='error' AND finished_at IS NOT NULL AND length(error_message)=1999`).Scan(&finished); err != nil || finished != 1 {
		t.Fatalf("finished=%d: %v", finished, err)
	}
}

func TestRouterDoesNotResetRunningBackups(t *testing.T) {
	ctx, pool := t.Context(), testdb.New(t)
	if err := db.Migrate(ctx, pool, "", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO backup_runs(status) VALUES ('running')"); err != nil {
		t.Fatal(err)
	}
	s := &Server{DB: pool}
	NewRouter(s)
	check := func(want string) {
		t.Helper()
		var status string
		if err := pool.QueryRow(ctx, "SELECT status FROM backup_runs").Scan(&status); err != nil || status != want {
			t.Fatalf("expected %s, got %s: %v", want, status, err)
		}
	}
	check("running")
	bg, cancel := context.WithCancel(ctx)
	s.startBackupScheduler(bg)
	cancel()
	check("error")
	if _, err := pool.Exec(ctx, "ALTER TABLE backup_config RENAME TO unavailable"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.getBackupConfig(ctx); err == nil {
		t.Fatal("database error treated as default backup configuration")
	}
}
