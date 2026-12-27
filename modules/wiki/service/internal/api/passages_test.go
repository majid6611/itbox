package api

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"it-platform/wiki/internal/dbx"
)

func TestSearchTerms(t *testing.T) {
	got := searchTerms("How do I reset my passwords for the VPN?")
	if want := []string{"reset", "password", "vpn"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := searchTerms("what is it?"); len(got) != 0 {
		t.Errorf("nothing to look for: %q", got)
	}
}

func TestParagraphs(t *testing.T) {
	got := paragraphs(`<h2>Leave</h2><p>22 days &amp; <strong>more</strong></p><ul><li><p>one</p></li></ul>`)
	if want := []string{"Leave", "22 days & more", "one"}; !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
}

func TestExcerptKeepsWhatMatches(t *testing.T) {
	paras := []string{strings.Repeat("filler ", 40), "Carry over up to 5 days.", "They expire in March.", strings.Repeat("other ", 40)}
	got := excerpt(paras, []string{"carry"}, 100)
	if got != "Carry over up to 5 days.\nThey expire in March." {
		t.Errorf("got %q", got)
	}
}

func TestPassagesFollowPagePermissions(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := t.Context()
	schema := fmt.Sprintf("p%d", time.Now().UnixNano())
	admin, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := dbx.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `
		INSERT INTO wiki_pages (id, path, title) VALUES (1, 'hr/leave', 'Leave'), (2, 'hr/pay', 'Salaries');
		INSERT INTO wiki_revisions (page_id, content, author) VALUES
			(1, '<p>old text about bananas</p>', 'x'),
			(1, '<p>Ask your manager for leave.</p>', 'x'),
			(2, '<p>The salary bands are secret. Managers only.</p>', 'x');
		INSERT INTO wiki_permissions (page_id, group_name, access) VALUES (2, 'hr', 'read');
	`); err != nil {
		t.Fatal(err)
	}
	s := &Server{DB: db}
	paths := func(groups []string, q string) []string {
		found, err := s.passages(ctx, groups, q)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, p := range found {
			out = append(out, p.Path)
		}
		slices.Sort(out)
		return out
	}
	q := "which manager decides salary and leave?"
	if got := paths(nil, q); !slices.Equal(got, []string{"hr/leave"}) {
		t.Errorf("no group sees only open pages: %q", got)
	}
	if got := paths([]string{"hr"}, q); !slices.Equal(got, []string{"hr/leave", "hr/pay"}) {
		t.Errorf("hr sees both: %q", got)
	}
	if got := paths(nil, "bananas"); len(got) != 0 {
		t.Errorf("only the current text counts: %q", got)
	}
}
