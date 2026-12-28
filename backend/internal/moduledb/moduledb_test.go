package moduledb_test

import (
	"context"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"it-platform/backend/internal/db"
	"it-platform/backend/internal/moduledb"
	"it-platform/backend/internal/modules"
	"it-platform/backend/internal/testdb"
)

var (
	statement = regexp.MustCompile(`^\s*(SELECT|INSERT|UPDATE|DELETE|WITH)\s`)
	// Not statements to check: web routes, the pieces of the two queries
	// below, and recording a migration (the platform has already done it).
	skipped = regexp.MustCompile(`^DELETE /|^UPDATE $|FROM transcripts t WHERE $|mail_accounts a ON a\.id = f\.account_id WHERE $|^\s*INSERT INTO schema_migrations`)
)

// assembled are the queries a module builds from pieces, as it would send them.
var assembled = map[string][]string{
	"tasks": {
		`UPDATE task_columns t SET position = x.n - 1 FROM unnest($1::bigint[]) WITH ORDINALITY AS x(id, n) WHERE t.id = x.id`,
		`UPDATE task_cards t SET position = x.n - 1 FROM unnest($1::bigint[]) WITH ORDINALITY AS x(id, n) WHERE t.id = x.id`,
	},
	"email": {
		`SELECT m.id, a.username FROM mail_messages m JOIN mail_folders f ON f.id = m.folder_id JOIN mail_accounts a ON a.id = f.account_id WHERE a.username = $1`,
	},
	"meeting-transcripts": {
		`SELECT t.id, ARRAY(SELECT name FROM transcript_speakers s WHERE s.meeting_id = t.meeting_id) FROM transcripts t
			WHERE custom_group_id IN (SELECT group_id FROM chat_group_members WHERE username = $1)`,
	},
}

// statements returns the SQL written in a module's code, constants joined.
func statements(t *testing.T, dir string) map[string]string {
	t.Helper()
	found := map[string]string{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		consts := map[string]constant.Value{}
		var eval func(ast.Expr) constant.Value
		eval = func(e ast.Expr) constant.Value {
			switch v := e.(type) {
			case *ast.BasicLit:
				if v.Kind == token.STRING {
					s, _ := strconv.Unquote(v.Value)
					return constant.MakeString(s)
				}
			case *ast.Ident:
				return consts[v.Name]
			case *ast.BinaryExpr:
				x, y := eval(v.X), eval(v.Y)
				if v.Op == token.ADD && x != nil && y != nil {
					return constant.BinaryOp(x, token.ADD, y)
				}
			}
			return nil
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if spec, ok := n.(*ast.ValueSpec); ok {
				for i, name := range spec.Names {
					if i < len(spec.Values) {
						if v := eval(spec.Values[i]); v != nil {
							consts[name.Name] = v
						}
					}
				}
			}
			e, ok := n.(ast.Expr)
			if !ok {
				return true
			}
			if _, ident := e.(*ast.Ident); ident {
				return true
			}
			if v := eval(e); v != nil {
				if s := constant.StringVal(v); statement.MatchString(s) && !skipped.MatchString(s) {
					found[s] = fset.Position(e.Pos()).String()
				}
				return false
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestEveryModuleStatementIsAllowedAndNothingElse(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	platform := os.Getenv("TEST_DATABASE_URL")
	var schema string
	if err := pool.QueryRow(ctx, `SELECT quote_ident(current_schema())`).Scan(&schema); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, pool, platform, t.TempDir()); err != nil {
		t.Fatal(err)
	}

	root, err := filepath.Abs("../../../modules")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var list []moduledb.Module
	for _, e := range entries {
		manifest, err := modules.LoadManifest(filepath.Join(root, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if !manifest.NeedsDatabase {
			continue
		}
		if manifest.Database == nil {
			t.Fatalf("%s uses the database but says nothing about what it needs", manifest.ID)
		}
		if err := moduledb.Migrate(ctx, pool, manifest.Dir); err != nil {
			t.Fatalf("%s: %v", manifest.ID, err)
		}
		list = append(list, moduledb.Module{ID: manifest.ID, Access: *manifest.Database})
	}
	if len(list) != 9 {
		t.Fatalf("expected 9 modules with a database, found %d", len(list))
	}
	for i := 0; i < 2; i++ { // repeating it changes nothing
		if err := moduledb.Sync(ctx, pool, platform, list); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, m := range list {
			role := pgx.Identifier{moduledb.Login(m.ID)}.Sanitize()
			if _, err := pool.Exec(context.Background(), "DROP OWNED BY "+role+"; DROP ROLE "+role); err != nil {
				t.Errorf("drop %s: %v", role, err)
			}
		}
	})

	login := func(id string) *pgx.Conn {
		address, err := moduledb.URL(platform, id)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := pgx.ParseConfig(address)
		if err != nil {
			t.Fatal(err)
		}
		cfg.RuntimeParams["search_path"] = schema
		conn, err := pgx.ConnectConfig(ctx, cfg)
		if err != nil {
			t.Fatalf("%s can't sign in: %v", id, err)
		}
		t.Cleanup(func() { conn.Close(context.Background()) })
		return conn
	}
	run := func(conn *pgx.Conn, sql string) error {
		_, err := conn.PgConn().Exec(ctx, sql).ReadAll()
		return err
	}

	for _, m := range list {
		conn := login(m.ID)
		sql := statements(t, filepath.Join(root, m.ID, "service"))
		for _, s := range assembled[m.ID] {
			sql[s] = "assembled"
		}
		if len(sql) < 3 {
			t.Errorf("%s: only %d statements found", m.ID, len(sql))
		}
		for s, at := range sql {
			if strings.Contains(s, "%s") || strings.Contains(s, "%d") { // a Sprintf template
				s = strings.NewReplacer("WHERE %s", "WHERE true", "$%d", "1", "%d", "1", "%s", "").Replace(s)
			}
			if strings.HasSuffix(strings.TrimSpace(s), "LIMIT") { // the number is appended
				s += " 10"
			}
			if err := run(conn, "EXPLAIN (GENERIC_PLAN) "+s); err != nil {
				t.Errorf("%s: %s: %v\n%s", m.ID, at, err, s)
			}
		}
		t.Logf("%s: %d statements allowed", m.ID, len(sql))

		for _, refused := range []string{
			"SELECT token FROM sessions",
			"SELECT token FROM employee_sessions",
			"SELECT password_hash FROM admin_users",
			"SELECT config FROM installed_modules",
			"UPDATE platform_settings SET base_domain = 'x'",
			"INSERT INTO disabled_users (username) VALUES ('x')",
			"SELECT message FROM system_log",
			"DELETE FROM schema_migrations",
			"CREATE TABLE intruder (x int)",
			"CREATE FUNCTION intruder() RETURNS int LANGUAGE sql AS 'SELECT 1'",
			"ALTER TABLE " + m.Access.Tables[0] + " ADD COLUMN x int",
			"DROP TABLE " + m.Access.Tables[0],
			"INSERT INTO module_db_settings VALUES (current_user, 'ldap-openldap')",
		} {
			if err := run(conn, refused); err == nil || !strings.Contains(err.Error(), "42501") {
				t.Errorf("%s: %q was not refused: %v", m.ID, refused, err)
			}
		}
		for _, other := range list {
			if other.ID == m.ID || contains(m.Access.Read, other.Access.Tables[0]) || contains(m.Access.Append, other.Access.Tables[0]) {
				continue
			}
			if err := run(conn, "SELECT 1 FROM "+other.Access.Tables[0]); err == nil {
				t.Errorf("%s can read %s's table", m.ID, other.ID)
			}
		}
	}

	// Settings are answered only to the logins listed for them.
	if _, err := pool.Exec(ctx, `INSERT INTO installed_modules (module_id, config) VALUES ('ldap-openldap', '{}'), ('s3-storage', '{}')`); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]map[string]int{
		"chat":   {"ldap-openldap": 1, "s3-storage": 1},
		"tasks":  {"ldap-openldap": 1, "s3-storage": 0},
		"voip":   {"ldap-openldap": 0, "s3-storage": 0},
		"assets": {"vpn-netbird": 0},
	} {
		conn := login(id)
		for module, n := range want {
			var got int
			if err := conn.QueryRow(ctx, `SELECT count(*) FROM itp_module_setting($1)`, module).Scan(&got); err != nil || got != n {
				t.Errorf("%s reading %s: %d rows, %v; want %d", id, module, got, err, n)
			}
		}
	}

	// A session check still works, and an uninstalled module can't sign in.
	if _, err := pool.Exec(ctx, `INSERT INTO employee_sessions VALUES ('tok', 'Ann', now(), now() + interval '1 hour')`); err != nil {
		t.Fatal(err)
	}
	var name string
	if err := login("chat").QueryRow(ctx, `SELECT * FROM itp_employee_username('tok')`).Scan(&name); err != nil || name != "ann" {
		t.Errorf("session check: %q, %v", name, err)
	}
	if err := moduledb.Disable(ctx, pool, "wiki"); err != nil {
		t.Fatal(err)
	}
	address, _ := moduledb.URL(platform, "wiki")
	if conn, err := pgx.Connect(ctx, address); err == nil {
		conn.Close(ctx)
		t.Error("a disabled login can still sign in")
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
