package api

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
)

// Backups are encrypted by rclone's "crypt" wrapped around the destination:
// contents and names are encrypted before they leave this server.
const (
	encryptedDir = "encrypted"
	vaultRoot    = "vault:"
	keyLength    = 26 // rand.Text
)

var errNoBackupKey = errors.New("save your backup key first: open the Backup page")

// formatKey splits a key into groups that can be read and typed.
func formatKey(key string) string {
	var groups []string
	for part := range slices.Chunk([]byte(key), 5) {
		groups = append(groups, string(part))
	}
	return strings.Join(groups, "-")
}

// normalizeKey accepts a key however it was copied; ok is false if it can't
// be one.
func normalizeKey(typed string) (string, bool) {
	key := strings.ToUpper(strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' || r == '\n' || r == '\r' || r == '\t' {
			return -1
		}
		return r
	}, typed))
	if len(key) != keyLength || strings.Trim(key, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
		return "", false
	}
	return key, true
}

func (s *Server) backupKey(ctx context.Context) (key string, saved bool, err error) {
	err = s.DB.QueryRow(ctx, `SELECT encryption_key, key_saved FROM backup_config WHERE id = true`).Scan(&key, &saved)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return key, saved, err
}

// The settings row may not exist yet; its schedule then is the usual daily.
func (s *Server) ensureBackupRow(ctx context.Context) error {
	_, err := s.DB.Exec(ctx, `INSERT INTO backup_config (id, schedule) VALUES (true, 'daily') ON CONFLICT (id) DO NOTHING`)
	return err
}

// createBackupKey makes the key if there is none and returns the one kept.
func (s *Server) createBackupKey(ctx context.Context) (string, bool, error) {
	if err := s.ensureBackupRow(ctx); err != nil {
		return "", false, err
	}
	if _, err := s.DB.Exec(ctx, `UPDATE backup_config SET encryption_key = $1 WHERE id = true AND encryption_key = ''`, rand.Text()); err != nil {
		return "", false, err
	}
	return s.backupKey(ctx)
}

func (s *Server) setBackupKey(ctx context.Context, key string) error {
	if err := s.ensureBackupRow(ctx); err != nil {
		return err
	}
	_, err := s.DB.Exec(ctx, `UPDATE backup_config SET encryption_key = $1, key_saved = true WHERE id = true`, key)
	return err
}

// vault wraps the destination in encryption. env gains the second remote.
func vault(env map[string]string, root, key string) (map[string]string, string, error) {
	password, err := obscureRclonePassword(key)
	if err != nil {
		return nil, "", err
	}
	env["RCLONE_CONFIG_VAULT_TYPE"] = "crypt"
	env["RCLONE_CONFIG_VAULT_REMOTE"] = root + "/" + encryptedDir
	env["RCLONE_CONFIG_VAULT_PASSWORD"] = password
	// Shorter encrypted names than the default, so fewer long ones are refused.
	env["RCLONE_CONFIG_VAULT_FILENAME_ENCODING"] = "base64"
	return env, vaultRoot, nil
}

// rcloneRemote is where backups are written: the configured destination,
// encrypted with the saved key.
func (s *Server) rcloneRemote(ctx context.Context) (map[string]string, string, error) {
	key, saved, err := s.backupKey(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("load the backup key: %w", err)
	}
	if !saved {
		return nil, "", errNoBackupKey
	}
	env, root, err := s.destinationRemote(ctx)
	if err != nil {
		return nil, "", err
	}
	return vault(env, root, key)
}

// readRemote is where backups are read from. A destination holding only a
// backup from before encryption is read as it is.
func (s *Server) readRemote(ctx context.Context) (map[string]string, string, error) {
	env, root, err := s.destinationRemote(ctx)
	if err != nil {
		return nil, "", err
	}
	// A destination that can't be listed is reported by the reading itself.
	top, err := s.listBackup(ctx, webdavBackupNetwork, env, root, "")
	if err == nil && isPlainBackup(top) {
		return env, root, nil
	}
	encrypted := err == nil && slices.ContainsFunc(top, func(e BackupFileEntry) bool { return e.IsDir && e.Name == encryptedDir })
	key, saved, err := s.backupKey(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("load the backup key: %w", err)
	}
	if !saved {
		return nil, "", errNoBackupKey
	}
	env, root, err = vault(env, root, key)
	if err != nil || !encrypted {
		return env, root, err
	}
	// With another key rclone can't read the names and shows nothing.
	inside, err := s.listBackup(ctx, webdavBackupNetwork, env, root, "")
	if err != nil {
		return nil, "", fmt.Errorf("read the backup: %w", err)
	}
	if len(inside) == 0 {
		return nil, "", errors.New("this backup key doesn't open the backup stored there. Enter the key it was made with")
	}
	return env, root, nil
}

func isPlainBackup(top []BackupFileEntry) bool {
	found := false
	for _, e := range top {
		if e.IsDir && e.Name == encryptedDir {
			return false
		}
		found = found || (e.IsDir && (e.Name == "platform" || e.Name == "webdav"))
	}
	return found
}

type BackupKeyOutput struct {
	Body struct {
		Saved bool `json:"saved"`
		// Key is filled only until the admin confirms having saved it.
		Key string `json:"key,omitempty"`
	}
}

type SetBackupKeyInput struct {
	SessionToken string `cookie:"itp_session"`
	Body         struct {
		Key string `json:"key"`
	}
}

func (s *Server) registerBackupKey(api huma.API) {
	output := func(key string, saved bool) *BackupKeyOutput {
		out := &BackupKeyOutput{}
		out.Body.Saved = saved
		if !saved {
			out.Body.Key = formatKey(key)
		}
		return out
	}
	huma.Register(api, huma.Operation{
		OperationID: "get-backup-key", Method: "GET", Path: "/api/backup/key",
		Summary: "The key backups are encrypted with, until it has been saved",
	}, func(ctx context.Context, in *GetBackupConfigInput) (*BackupKeyOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		key, saved, err := s.createBackupKey(ctx)
		if err != nil {
			return nil, internalError("create the backup key", err)
		}
		return output(key, saved), nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "confirm-backup-key", Method: "POST", Path: "/api/backup/key/confirm",
		Summary: "Say that the backup key has been saved",
	}, func(ctx context.Context, in *GetBackupConfigInput) (*BackupKeyOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		key, _, err := s.createBackupKey(ctx)
		if err == nil {
			err = s.setBackupKey(ctx, key)
		}
		if err != nil {
			return nil, internalError("save the backup key", err)
		}
		return output(key, true), nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "set-backup-key", Method: "POST", Path: "/api/backup/key",
		Summary: "Use a backup key from before, e.g. to restore onto a new server",
	}, func(ctx context.Context, in *SetBackupKeyInput) (*BackupKeyOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		key, ok := normalizeKey(in.Body.Key)
		if !ok {
			return nil, huma.Error400BadRequest("That isn't a backup key: it is 26 letters and digits.")
		}
		if err := s.setBackupKey(ctx, key); err != nil {
			return nil, internalError("save the backup key", err)
		}
		return output(key, true), nil
	})
}
