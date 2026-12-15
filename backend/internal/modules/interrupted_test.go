package modules

import (
	"context"
	"strings"
	"testing"

	"it-platform/backend/internal/syslog"
	"it-platform/backend/internal/testdb"
)

func TestInterruptedInstallsAreMarkedFailed(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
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
