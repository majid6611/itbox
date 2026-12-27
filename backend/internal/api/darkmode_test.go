package api

import (
	"testing"

	"it-platform/backend/internal/db"
	"it-platform/backend/internal/testdb"
)

func TestDarkModeIsEachPersonsOwn(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	if err := db.Migrate(ctx, pool, "", ""); err != nil {
		t.Fatal(err)
	}
	s := &Server{DB: pool}
	for range 2 { // choosing twice is not an error
		if err := s.setDarkMode(ctx, employeeLanguage, "sam", true); err != nil {
			t.Fatal(err)
		}
	}
	if !s.darkMode(ctx, employeeLanguage, "sam") || s.darkMode(ctx, adminLanguage, "sam") {
		t.Error("an admin and an employee with the same name are different people")
	}
	if err := s.setDarkMode(ctx, employeeLanguage, "sam", false); err != nil {
		t.Fatal(err)
	}
	if s.darkMode(ctx, employeeLanguage, "sam") {
		t.Error("still dark")
	}
}
