package modules

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"it-platform/backend/internal/syslog"
)

func TestInterruptedInstallsAreMarkedFailed(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	pool.Exec(ctx, "DROP SCHEMA public CASCADE; CREATE SCHEMA public;")
	if _, err := pool.Exec(ctx, `CREATE TABLE installed_modules (module_id text PRIMARY KEY, status text NOT NULL, error_message text, updated_at timestamptz NOT NULL DEFAULT now());
		INSERT INTO installed_modules (module_id, status) VALUES ('jitsi','installing'), ('wiki','running'), ('chat','error')`); err != nil {
		t.Fatal(err)
	}
	syslog.Default = nil // no log table here; the call must cope
	m := &Manager{db: pool}
	m.FailInterruptedInstalls(ctx)

	got := map[string]string{}
	var msg string
	rows, _ := pool.Query(ctx, `SELECT module_id, status, coalesce(error_message,'') FROM installed_modules`)
	for rows.Next() {
		var id, st, em string
		rows.Scan(&id, &st, &em)
		got[id] = st
		if id == "jitsi" {
			msg = em
		}
	}
	rows.Close()
	if got["jitsi"] != "error" || got["wiki"] != "running" || got["chat"] != "error" {
		t.Errorf("got %v", got)
	}
	if !strings.Contains(msg, "interrupted") {
		t.Errorf("the failure needs a reason, got %q", msg)
	}
}
