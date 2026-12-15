package auth

import (
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestEmployeeAccess(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1
	cfg.ConnConfig.RuntimeParams["search_path"] = "pg_temp"
	ctx := t.Context()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	_, err = pool.Exec(ctx, `
		CREATE TEMP TABLE disabled_users(username text PRIMARY KEY);
		CREATE TEMP TABLE employee_sessions(token text PRIMARY KEY, username text, expires_at timestamptz);
		INSERT INTO disabled_users VALUES ('alice');
		INSERT INTO employee_sessions VALUES ('active','Bob',now()+interval '1 hour'),
			('disabled','Alice',now()+interval '1 hour'),('expired','bob',now())`)
	if err != nil {
		t.Fatal(err)
	}
	if name, err := ValidateEmployeeSession(ctx, pool, "active"); err != nil || name != "bob" {
		t.Fatalf("active employee: %q, %v", name, err)
	}
	for _, token := range []string{"disabled", "expired", "missing", ""} {
		if _, err := ValidateEmployeeSession(ctx, pool, token); !errors.Is(err, ErrInvalidSession) {
			t.Errorf("%q should be denied: %v", token, err)
		}
	}
}
