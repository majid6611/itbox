package employee

import (
	"context"
	"errors"
	"testing"

	"it-platform/backend/internal/db"
	"it-platform/backend/internal/testdb"
)

type verifier func(string, string) (bool, error)

func (v verifier) VerifyPassword(u, p string) (bool, error) { return v(u, p) }

func TestEmployeeSessionLifecycle(t *testing.T) {
	ctx, pool := t.Context(), testdb.New(t)
	if err := db.Migrate(ctx, pool, "", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	s := NewService(pool)
	verify := verifier(func(u, p string) (bool, error) { return p == "fixture", nil })
	login := func(name string) string {
		t.Helper()
		token, err := s.Login(ctx, verify, name, "fixture")
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	check := func(token, want string) {
		t.Helper()
		got, err := s.ValidateSession(ctx, token)
		if got != want || (err == nil) != (want != "") {
			t.Fatalf("want %q, got %q (%v)", want, got, err)
		}
	}
	first, other, bob := login("Alice"), login("alice"), login("bob")
	check(first, "alice")
	if err := s.RevokeOthers(ctx, "Alice", first); err != nil {
		t.Fatal(err)
	}
	check(first, "alice")
	check(other, "")
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.Disable(cancelled, "ALICE"); err != nil {
		t.Fatal(err)
	}
	check(first, "")
	check(bob, "bob")
	if _, err := s.Login(ctx, verify, "alice", "fixture"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("disabled login: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO employee_sessions(token,username,expires_at)
		VALUES ('stale','Alice',now()+interval '1 hour'),('expired','bob',now())`); err != nil {
		t.Fatal(err)
	}
	check("stale", "")
	check("expired", "")
	if err := s.Logout(ctx, bob); err != nil {
		t.Fatal(err)
	}
	check(bob, "")
}

func TestResetRevokesInFlightLogin(t *testing.T) {
	ctx, pool := t.Context(), testdb.New(t)
	if err := db.Migrate(ctx, pool, "", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	s := NewService(pool)
	started, resume := make(chan struct{}), make(chan struct{})
	verify := verifier(func(u, p string) (bool, error) {
		close(started)
		<-resume
		return true, nil
	})
	done := make(chan error, 1)
	go func() {
		_, err := s.Login(ctx, verify, "alice", "fixture")
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("login ended before verification: %v", err)
	}
	revoked := make(chan error, 1)
	go func() { revoked <- s.RevokeAll(ctx, "alice") }()
	close(resume)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := <-revoked; err != nil {
		t.Fatal(err)
	}
	var remaining int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM employee_sessions").Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("sessions remaining: %d (%v)", remaining, err)
	}
}
