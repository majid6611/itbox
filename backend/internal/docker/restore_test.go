package docker

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Run the production scripts against a private cluster, never TEST_DATABASE_URL.
func TestPlatformRestore(t *testing.T) {
	if os.Getenv("TEST_DOCKER") == "" {
		t.Skip("TEST_DOCKER not set")
	}
	var migrations bytes.Buffer
	files, err := filepath.Glob("../db/migrations/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("find migrations: %v", err)
	}
	for _, file := range files {
		sql, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		migrations.Write(sql)
		migrations.WriteByte('\n')
	}
	const drill = `
export PGHOST=/tmp DBURL=postgres
initdb -D /tmp/cluster -A trust >/dev/null
pg_ctl -D /tmp/cluster -o "-k /tmp" -l /tmp/server.log -w start
psql -Xq -v ON_ERROR_STOP=1
sql() { psql -XAtq -v ON_ERROR_STOP=1 -c "$1"; }
sql "INSERT INTO admin_users(email,password_hash) VALUES ('before@example.test','fixture');
     INSERT INTO sessions(token,admin_user_id,expires_at) SELECT 'admin-token',id,now()+interval '1 day' FROM admin_users;
     INSERT INTO employee_sessions(token,username,expires_at) VALUES ('employee-token','alice',now()+interval '1 day');
     INSERT INTO installed_modules(module_id,status) VALUES ('wiki','running');"
sh -c "$1" > /tmp/archive
pg_restore -l /tmp/archive > /tmp/list
if grep -E 'TABLE DATA public (employee_)?sessions ' /tmp/list; then exit 1; fi
# Also check an older archive that included both session tables.
sh -c "$3" > /tmp/legacy
sql "UPDATE admin_users SET email='after@example.test';
     UPDATE installed_modules SET status='stopped';
     INSERT INTO audit_log(action) VALUES ('after');
     INSERT INTO backup_runs(status) VALUES ('running');
     INSERT INTO backup_config(schedule) VALUES ('daily');"
head -c 128 /tmp/archive > /tmp/broken
if sh -c "$2" < /tmp/broken; then exit 1; fi
test "$(sql 'SELECT email FROM admin_users')" = after@example.test
sh -c "$2" < /tmp/archive
test "$(sql 'SELECT count(*) FROM sessions')" = 0
test "$(sql 'SELECT count(*) FROM employee_sessions')" = 0
sh -c "$2" < /tmp/legacy
test "$(sql 'SELECT count(*) FROM sessions')" = 0
test "$(sql 'SELECT count(*) FROM employee_sessions')" = 0
test "$(sql 'SELECT email FROM admin_users')" = before@example.test
test "$(sql 'SELECT status FROM installed_modules')" = running
test "$(sql 'SELECT action FROM audit_log')" = after
test "$(sql 'SELECT status FROM backup_runs')" = running
test "$(sql 'SELECT schedule FROM backup_config')" = daily
if sql "UPDATE audit_log SET action='changed'"; then exit 1; fi
test "$(sql 'SELECT action FROM audit_log')" = after
`
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", "run", "--rm", "-i", "--network", "none",
		"--user", "postgres", "postgres:16-alpine", "sh", "-ec", drill, "drill", databaseDumpScript(), databaseRestoreScript,
		strings.Replace(databaseDumpScript(), " --exclude-table-data=public.sessions --exclude-table-data=public.employee_sessions", "", 1))
	cmd.Stdin = &migrations
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("restore drill: %v\n%s", err, out)
	}
}
