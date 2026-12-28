// Package moduledb gives each module its own PostgreSQL login, which may only
// read and write the rows the module needs. The login owns nothing: the
// platform applies the module's migrations itself.
package moduledb

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Access is a manifest's `database:` block: everything the module's login may
// touch besides what every module gets (see Sync).
type Access struct {
	Tables       []string `yaml:"tables"`        // its own: read and write
	Read         []string `yaml:"read"`          // another module's: read
	Append       []string `yaml:"append"`        // another module's: read and add
	Settings     []string `yaml:"settings"`      // modules whose settings it may read
	AlertWebhook bool     `yaml:"alert_webhook"` // the platform's alert address
}

// Module is one installed module to give access to.
type Module struct {
	ID     string
	Access Access
}

// Login is the database role name of a module.
func Login(moduleID string) string { return "itm_" + strings.ReplaceAll(moduleID, "-", "_") }

// password is derived from the platform's own, so nothing has to be stored or
// backed up, and it stays the same after a restore.
func password(platform *url.URL, login string) string {
	secret, _ := platform.User.Password()
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(login))
	return hex.EncodeToString(mac.Sum(nil))
}

// URL is the platform's database address with the module's login in it.
func URL(platformURL, moduleID string) (string, error) {
	u, err := url.Parse(platformURL)
	if err != nil || u.User == nil {
		return "", errors.New("the platform's DATABASE_URL has no user in it")
	}
	login := Login(moduleID)
	u.User = url.UserPassword(login, password(u, login))
	return u.String(), nil
}

// Migrate applies the module's not-yet-recorded migrations, read from the
// source it ships with, in the way the module itself used to.
func Migrate(ctx context.Context, pool *pgxpool.Pool, moduleDir string) error {
	dir := filepath.Join(moduleDir, "service", "internal", "dbx", "migrations")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("the module's database migrations are missing (%s)", dir)
	}
	if err != nil {
		return err
	}
	names := []string{}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		sql, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, `INSERT INTO schema_migrations (filename) VALUES ($1) ON CONFLICT DO NOTHING`, name)
			if err != nil || tag.RowsAffected() == 0 {
				return err
			}
			_, err = tx.Exec(ctx, string(sql))
			return err
		})
		if err != nil {
			return fmt.Errorf("apply migration %s: %w", name, err)
		}
	}
	return nil
}

// Sync creates each module's login and sets exactly its permissions, in one
// transaction. It is safe to repeat, and has to be repeated after anything
// that creates tables: an install, or a restored database.
func Sync(ctx context.Context, pool *pgxpool.Pool, platformURL string, modules []Module) error {
	u, err := url.Parse(platformURL)
	if err != nil || u.User == nil {
		return errors.New("the platform's DATABASE_URL has no user in it")
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('itp-module-db'))`); err != nil {
			return err
		}
		var schema string
		if err := tx.QueryRow(ctx, `SELECT quote_ident(current_schema())`).Scan(&schema); err != nil {
			return err
		}
		for _, m := range modules {
			if err := syncOne(ctx, tx, schema, password(u, Login(m.ID)), m); err != nil {
				return fmt.Errorf("database access for %s: %w", m.ID, err)
			}
		}
		return nil
	})
}

func syncOne(ctx context.Context, tx pgx.Tx, schema, pass string, m Module) error {
	login := Login(m.ID)
	role := pgx.Identifier{login}.Sanitize()
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_roles WHERE rolname = $1)`, login).Scan(&exists); err != nil {
		return err
	}
	var statements []string
	if !exists {
		statements = append(statements, "CREATE ROLE "+role)
	}
	statements = append(statements,
		// pass is hex, so it needs no quoting.
		"ALTER ROLE "+role+" LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD '"+pass+"'",
		"REVOKE ALL ON ALL TABLES IN SCHEMA "+schema+" FROM "+role,
		"REVOKE ALL ON ALL SEQUENCES IN SCHEMA "+schema+" FROM "+role,
		"GRANT USAGE ON SCHEMA "+schema+" TO "+role,
		"GRANT EXECUTE ON FUNCTION itp_admin_email(text), itp_employee_username(text), itp_module_setting(text) TO "+role,
	)
	for _, s := range statements {
		if _, err := tx.Exec(ctx, s); err != nil {
			return err
		}
	}

	grant := func(table, privileges string, writes bool) error {
		var found *string
		if err := tx.QueryRow(ctx, `SELECT to_regclass(quote_ident($1))::text`, table).Scan(&found); err != nil || found == nil {
			return err // a neighbour that isn't installed: nothing to grant
		}
		if _, err := tx.Exec(ctx, "GRANT "+privileges+" ON "+pgx.Identifier{table}.Sanitize()+" TO "+role); err != nil {
			return err
		}
		if !writes {
			return nil
		}
		rows, err := tx.Query(ctx, `
			SELECT s.oid::regclass::text FROM pg_depend d JOIN pg_class s ON s.oid = d.objid AND s.relkind = 'S'
			WHERE d.refobjid = to_regclass(quote_ident($1)) AND d.deptype IN ('a', 'i')`, table)
		if err != nil {
			return err
		}
		sequences, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, s := range sequences { // regclass output is already quoted
			if _, err := tx.Exec(ctx, "GRANT USAGE, SELECT ON SEQUENCE "+s+" TO "+role); err != nil {
				return err
			}
		}
		return nil
	}

	type want struct {
		tables     []string
		privileges string
		writes     bool
	}
	wants := []want{
		{m.Access.Tables, "SELECT, INSERT, UPDATE, DELETE", true},
		{m.Access.Read, "SELECT", false},
		{m.Access.Append, "SELECT, INSERT", true},
		// Every module: who is disabled, the system log, which migrations ran.
		{[]string{"disabled_users"}, "SELECT (username)", false},
		{[]string{"system_log"}, "INSERT", true},
		{[]string{"schema_migrations"}, "SELECT", false},
	}
	if m.Access.AlertWebhook {
		wants = append(wants, want{[]string{"platform_settings"}, "SELECT (id, alert_webhook)", false})
	}
	for _, w := range wants {
		for _, table := range w.tables {
			if err := grant(table, w.privileges, w.writes); err != nil {
				return err
			}
		}
	}

	if _, err := tx.Exec(ctx, `DELETE FROM module_db_settings WHERE login = $1`, login); err != nil {
		return err
	}
	for _, s := range m.Access.Settings {
		if _, err := tx.Exec(ctx, `INSERT INTO module_db_settings (login, module_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, login, s); err != nil {
			return err
		}
	}
	return nil
}

// Disable stops an uninstalled module's login from being used.
func Disable(ctx context.Context, pool *pgxpool.Pool, moduleID string) error {
	login := Login(moduleID)
	var exists bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_roles WHERE rolname = $1)`, login).Scan(&exists); err != nil || !exists {
		return err
	}
	_, err := pool.Exec(ctx, "ALTER ROLE "+pgx.Identifier{login}.Sanitize()+" NOLOGIN")
	return err
}
