package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

var ErrInvalidCredentials = errors.New("invalid email or password")

const sessionTTL = 7 * 24 * time.Hour

type Service struct {
	db *pgxpool.Pool
}

func NewService(db *pgxpool.Pool) *Service {
	return &Service{db: db}
}

// EnsureAdmin seeds the first admin user from env-provided credentials if
// no admin users exist yet. Safe to call on every boot.
func (s *Service) EnsureAdmin(ctx context.Context, email, password string) error {
	if email == "" || password == "" {
		return nil
	}
	var count int
	if err := s.db.QueryRow(ctx, `SELECT count(*) FROM admin_users`).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `INSERT INTO admin_users (email, password_hash) VALUES ($1, $2)`, email, string(hash))
	return err
}

func (s *Service) Login(ctx context.Context, email, password string) (token string, err error) {
	var id, hash string
	err = s.db.QueryRow(ctx, `SELECT id, password_hash FROM admin_users WHERE email = $1`, email).Scan(&id, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrInvalidCredentials
	}
	if err != nil {
		return "", err
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return "", ErrInvalidCredentials
	}

	token, err = randomToken()
	if err != nil {
		return "", err
	}
	// Serialize issuance with password changes. If the password changed
	// while bcrypt was running the old check cannot create a new session.
	tag, err := s.db.Exec(ctx, `
		INSERT INTO sessions (token, admin_user_id, expires_at)
		SELECT $1, id, $3 FROM admin_users
		WHERE id = $2 AND password_hash = $4 FOR UPDATE`,
		token, id, time.Now().Add(sessionTTL), hash)
	if err == nil && tag.RowsAffected() == 0 {
		return "", ErrInvalidCredentials
	}
	if err != nil {
		return "", err
	}
	return token, nil
}

func (s *Service) Logout(ctx context.Context, token string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM sessions WHERE token = $1`, token)
	return err
}

// ValidateSession returns the admin user's email for a valid, unexpired token.
func (s *Service) ValidateSession(ctx context.Context, token string) (email string, err error) {
	err = s.db.QueryRow(ctx, `
		SELECT admin_users.email FROM sessions
		JOIN admin_users ON admin_users.id = sessions.admin_user_id
		WHERE sessions.token = $1 AND sessions.expires_at > now()
	`, token).Scan(&email)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errors.New("session not found or expired")
	}
	return email, err
}

// MinPasswordLength is the shortest admin password accepted.
const MinPasswordLength = 8

// ChangePassword sets a new password for the admin with this email after
// checking the current one, and signs every other session of that admin out
// (keepToken, the caller's own, stays). Returns ErrInvalidCredentials when
// the current password is wrong.
func (s *Service) ChangePassword(ctx context.Context, email, current, next, keepToken string) error {
	var id, hash string
	err := s.db.QueryRow(ctx, `SELECT id, password_hash FROM admin_users WHERE email = $1`, email).Scan(&id, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrInvalidCredentials
	}
	if err != nil {
		return err
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(current)) != nil {
		return ErrInvalidCredentials
	}
	newHash, err := bcrypt.GenerateFromPassword([]byte(next), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE admin_users SET password_hash = $2
			WHERE id = $1 AND password_hash = $3`, id, string(newHash), hash)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrInvalidCredentials
		}
		_, err = tx.Exec(ctx, `DELETE FROM sessions WHERE admin_user_id = $1 AND token <> $2`, id, keepToken)
		return err
	})
}

// knownDefaultPasswords are the placeholders shipped in .env.example and
// docs; an admin still using one is an open door.
var knownDefaultPasswords = []string{"change-me", "changeme", "admin", "password", "admin123"}

// UsesDefaultPassword reports whether any admin account still has one of the
// well-known placeholder passwords.
func (s *Service) UsesDefaultPassword(ctx context.Context) (bool, error) {
	rows, err := s.db.Query(ctx, `SELECT password_hash FROM admin_users`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var hash string
		if err := rows.Scan(&hash); err != nil {
			return false, err
		}
		for _, p := range knownDefaultPasswords {
			if bcrypt.CompareHashAndPassword([]byte(hash), []byte(p)) == nil {
				return true, nil
			}
		}
	}
	return false, rows.Err()
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
