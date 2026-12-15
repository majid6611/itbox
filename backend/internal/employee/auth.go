// Package employee handles company (LDAP) user sessions for the
// employee portal — deliberately separate from the admin package's own
// admin_users/sessions and cookie, per explicit design: employees never
// share the admin's login, even though both ultimately live in the same
// Postgres database.
package employee

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrInvalidCredentials = errors.New("invalid username or password")

const sessionTTL = 7 * 24 * time.Hour

type Service struct {
	db *pgxpool.Pool
}

func NewService(db *pgxpool.Pool) *Service {
	return &Service{db: db}
}

type passwordVerifier interface {
	VerifyPassword(username, password string) (bool, error)
}

// Serialize login and revocation for one account, including across replicas.
// A login already checking an old LDAP password must finish before a reset
// can declare all previously issued sessions revoked.
func (s *Service) withAccount(ctx context.Context, username string, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(lower($1), 141))`, username); err != nil {
			return err
		}
		return fn(tx)
	})
}

func (s *Service) Login(ctx context.Context, dir passwordVerifier, username, password string) (string, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	if username == "" || password == "" {
		return "", ErrInvalidCredentials
	}
	token, err := randomToken()
	if err != nil {
		return "", err
	}
	err = s.withAccount(ctx, username, func(tx pgx.Tx) error {
		var disabled bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM disabled_users WHERE lower(username)=$1)`, username).Scan(&disabled); err != nil {
			return err
		}
		if disabled {
			return ErrInvalidCredentials
		}
		ok, err := dir.VerifyPassword(username, password)
		if err != nil {
			return err
		}
		if !ok {
			return ErrInvalidCredentials
		}
		if _, err := tx.Exec(ctx, `DELETE FROM employee_sessions WHERE expires_at <= now()`); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO employee_sessions (token, username, expires_at) VALUES ($1, $2, $3)`,
			token, username, time.Now().Add(sessionTTL))
		return err
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

// RecordLogin remembers that someone just signed in, and from which address,
// for the dashboard's "who signed in and when".
func (s *Service) RecordLogin(ctx context.Context, username, ip string) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO user_logins (username, last_login_at, last_ip) VALUES ($1, now(), $2)
		ON CONFLICT (username) DO UPDATE
		SET last_login_at = now(), last_ip = $2, login_count = user_logins.login_count + 1
	`, username, ip)
	return err
}

// Once LDAP has changed, finish revocation even if the browser disconnects.
func (s *Service) revoke(ctx context.Context, username, keepToken string, disable bool) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	return s.withAccount(ctx, username, func(tx pgx.Tx) error {
		if disable {
			if _, err := tx.Exec(ctx, `INSERT INTO disabled_users(username) VALUES (lower($1)) ON CONFLICT DO NOTHING`, username); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `DELETE FROM employee_sessions WHERE lower(username)=lower($1) AND ($2='' OR token<>$2)`, username, keepToken)
		return err
	})
}

func (s *Service) Disable(ctx context.Context, username string) error {
	return s.revoke(ctx, username, "", true)
}

func (s *Service) RevokeAll(ctx context.Context, username string) error {
	return s.revoke(ctx, username, "", false)
}

func (s *Service) RevokeOthers(ctx context.Context, username, keepToken string) error {
	return s.revoke(ctx, username, keepToken, false)
}

func (s *Service) Logout(ctx context.Context, token string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM employee_sessions WHERE token = $1`, token)
	return err
}

// ValidateSession returns the employee's username for a valid, unexpired
// token.
func (s *Service) ValidateSession(ctx context.Context, token string) (username string, err error) {
	err = s.db.QueryRow(ctx, `
		SELECT lower(s.username) FROM employee_sessions s WHERE s.token = $1 AND s.expires_at > now()
		AND NOT EXISTS (SELECT FROM disabled_users d WHERE lower(d.username)=lower(s.username))
	`, token).Scan(&username)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errors.New("session not found or expired")
	}
	return username, err
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
