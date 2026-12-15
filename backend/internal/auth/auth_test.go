package auth

import (
	"errors"
	"testing"

	"it-platform/backend/internal/db"
	"it-platform/backend/internal/testdb"
)

func TestAdminSessionLifecycle(t *testing.T) {
	ctx, pool := t.Context(), testdb.New(t)
	if err := db.Migrate(ctx, pool, "", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	s := NewService(pool)
	const email, old, next = "admin@example.test", "initial-password", "updated-password"
	if err := s.EnsureAdmin(ctx, email, old); err != nil {
		t.Fatal(err)
	}
	login := func(password string) string {
		t.Helper()
		token, err := s.Login(ctx, email, password)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	first, other := login(old), login(old)
	sql := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	// A DB error during revocation must also undo the password write.
	sql("ALTER TABLE sessions RENAME TO unavailable_sessions")
	if err := s.ChangePassword(ctx, email, old, next, first); err == nil {
		t.Fatal("reported success despite failed revocation")
	}
	sql("ALTER TABLE unavailable_sessions RENAME TO sessions")
	if err := s.ChangePassword(ctx, email, old, next, first); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Login(ctx, email, old); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old credentials: %v", err)
	}
	if got, err := s.ValidateSession(ctx, first); err != nil || got != email {
		t.Fatalf("current session lost: %v", err)
	}
	if _, err := s.ValidateSession(ctx, other); err == nil {
		t.Fatal("second session survived password change")
	}
	expired := login(next)
	sql("UPDATE sessions SET expires_at=now() WHERE token=$1", expired)
	if _, err := s.ValidateSession(ctx, expired); err == nil {
		t.Fatal("expired session accepted")
	}
	if err := s.Logout(ctx, first); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ValidateSession(ctx, first); err == nil {
		t.Fatal("logged-out session accepted")
	}
}
