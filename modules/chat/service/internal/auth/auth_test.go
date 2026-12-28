package auth

import (
	"context"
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
	cfg.ConnConfig.RuntimeParams["search_path"] = "itp_auth_test"
	ctx := t.Context()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	defer pool.Exec(context.Background(), `DROP SCHEMA itp_auth_test CASCADE`)
	_, err = pool.Exec(ctx, `
		DROP SCHEMA IF EXISTS itp_auth_test CASCADE;
		CREATE SCHEMA itp_auth_test;
		CREATE TABLE disabled_users(username text PRIMARY KEY);
		CREATE TABLE employee_sessions(token text PRIMARY KEY, username text, expires_at timestamptz);
		CREATE FUNCTION itp_employee_username(t text) RETURNS SETOF text LANGUAGE sql SET search_path FROM CURRENT AS
			'SELECT lower(s.username) FROM employee_sessions s WHERE s.token = t AND s.expires_at > now() AND NOT EXISTS (SELECT FROM disabled_users d WHERE lower(d.username) = lower(s.username))';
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
