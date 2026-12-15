package dbx

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Run with TEST_DATABASE_URL pointing at a disposable PostgreSQL database.
func TestSystemLogWritesAndThrottles(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	// Keep the migration and logger on one session. PostgreSQL creates
	// everything in its temporary schema and removes it on disconnect.
	migration, err := os.ReadFile("../../../../../backend/internal/db/migrations/0018_system_log.sql")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1
	cfg.MinConns = 0
	cfg.ConnConfig.RuntimeParams["search_path"] = "pg_temp"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, string(migration)); err != nil {
		t.Fatal(err)
	}

	// Isolate the process-wide throttle, including repeated runs with -count.
	sysMu.Lock()
	oldPool, oldSource, oldRecent := sysPool, sysSource, sysRecent
	sysRecent = make(map[string]time.Time)
	sysMu.Unlock()
	defer func() {
		sysMu.Lock()
		sysPool, sysSource, sysRecent = oldPool, oldSource, oldRecent
		sysMu.Unlock()
	}()
	EnableSystemLog(pool, "wiki")
	for i := 0; i < 5; i++ {
		SystemLog("error", "storage unreachable: %s", "dial tcp") // repeats: written once
	}
	SystemLog("info", "Started")
	var errors, starts, total int
	err = pool.QueryRow(ctx, `SELECT
		count(*) FILTER (WHERE source = 'wiki' AND level = 'error' AND message = 'storage unreachable: dial tcp'),
		count(*) FILTER (WHERE source = 'wiki' AND level = 'info' AND message = 'Started'),
		count(*) FROM system_log`).Scan(&errors, &starts, &total)
	if err != nil {
		t.Fatal(err)
	}
	if errors != 1 || starts != 1 || total != 2 {
		t.Fatalf("want one error and one start, got %d errors, %d starts, %d total", errors, starts, total)
	}
}
