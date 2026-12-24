package api

import (
	"testing"

	"it-platform/backend/internal/db"
	"it-platform/backend/internal/testdb"
)

func TestLanguagePrecedence(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	if err := db.Migrate(ctx, pool, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO platform_settings (id, base_domain) VALUES (true, 'x.test') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	s := &Server{DB: pool}
	company := func(want string) {
		t.Helper()
		if got := s.companyLanguage(ctx); got != want {
			t.Errorf("company language = %q, want %q", got, want)
		}
	}
	company("en")
	s.DefaultLanguage = "xx"
	company("en")
	s.DefaultLanguage = "fa"
	company("fa")
	if _, err := pool.Exec(ctx, `UPDATE platform_settings SET language = 'fr'`); err != nil {
		t.Fatal(err)
	}
	company("fr")

	if err := s.setPersonalLanguage(ctx, employeeLanguage, "sam", "es"); err != nil {
		t.Fatal(err)
	}
	if got := s.personalLanguage(ctx, employeeLanguage, "sam"); got != "es" {
		t.Errorf("personal = %q", got)
	}
	// An admin and an employee with the same name are different people.
	if got := s.personalLanguage(ctx, adminLanguage, "sam"); got != "" {
		t.Errorf("admin choice = %q", got)
	}
	if err := s.setPersonalLanguage(ctx, employeeLanguage, "sam", "de"); err == nil {
		t.Error("an unsupported language was accepted")
	}
	if err := s.setPersonalLanguage(ctx, employeeLanguage, "sam", ""); err != nil {
		t.Fatal(err)
	}
	if got := s.personalLanguage(ctx, employeeLanguage, "sam"); got != "" {
		t.Errorf("after reset = %q", got)
	}
}
