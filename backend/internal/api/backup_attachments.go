package api

import (
	"context"
	"fmt"
	"maps"
	"path"
	"time"
)

// Wiki and chat keep their attachments as objects in the Backup Storage
// module's bucket, beside (not inside) what a backup writes. They are copied
// under attachments/ at the destination and put back on a platform restore.
// Copy, never sync: a file deleted since the last backup stays in the backup.
var attachmentFolders = []string{"wiki", "chat"}

const attachmentsBackupDir = "attachments"

// backupAttachments copies from store (the module's bucket, rclone remote
// "store") to the backup destination. env holds both remotes.
func (s *Server) backupAttachments(ctx context.Context, network string, env map[string]string, store, root string) error {
	for _, dir := range attachmentFolders {
		if _, err := s.Docker.Rclone(ctx, network, env, "copy", store+"/"+dir, path.Join(root, attachmentsBackupDir, dir)); err != nil {
			return err
		}
	}
	return nil
}

// restoreAttachments is the reverse. A backup without any (made before this
// existed, or with nothing attached) has nothing to do.
func (s *Server) restoreAttachments(ctx context.Context, network string, env map[string]string, root, store string) error {
	top, err := s.listBackup(ctx, network, env, root, "")
	if err != nil {
		return err
	}
	for _, e := range top {
		if !e.IsDir || e.Name != attachmentsBackupDir {
			continue
		}
		folders, err := s.listBackup(ctx, network, env, root, attachmentsBackupDir)
		if err != nil {
			return err
		}
		for _, f := range folders {
			if _, err := s.Docker.Rclone(ctx, network, env, "copy", path.Join(root, attachmentsBackupDir, f.Name), store+"/"+f.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

// garageEnv is the rclone settings for the Backup Storage module under the
// given remote name.
func (s *Server) garageEnv(remote string, config map[string]string) map[string]string {
	prefix := "RCLONE_CONFIG_" + remote + "_"
	return map[string]string{
		prefix + "TYPE":              "s3",
		prefix + "PROVIDER":          "Other",
		prefix + "ACCESS_KEY_ID":     config["access_key"],
		prefix + "SECRET_ACCESS_KEY": config["secret_key"],
		prefix + "ENDPOINT":          "http://" + s.Modules.ServiceAddr("s3-storage", "garage", 3900),
		prefix + "REGION":            "garage",
	}
}

type attachmentStore struct {
	env  map[string]string
	path string // "store:<bucket>"
}

// with returns the destination's settings plus the store's.
func (a *attachmentStore) with(env map[string]string) map[string]string {
	out := maps.Clone(env)
	maps.Copy(out, a.env)
	return out
}

// attachmentStore is nil when the module isn't installed: then nothing can
// have been attached.
func (s *Server) attachmentStore(ctx context.Context) (*attachmentStore, error) {
	st, ok, err := s.Modules.GetInstalled(ctx, "s3-storage")
	if err != nil {
		return nil, err
	}
	if !ok || st.Status == "not_installed" {
		return nil, nil
	}
	if st.Status != "running" {
		return nil, fmt.Errorf("the Backup Storage module isn't running")
	}
	return &attachmentStore{env: s.garageEnv("STORE", st.Config), path: "store:" + st.Config["default_bucket"]}, nil
}

// restorePlatformAttachments runs after the database is back and before wiki
// and chat start. local is the store that was running before the restore when
// it is also where the backup lives; otherwise it is nil and the module is set
// up from the restored settings first.
func (s *Server) restorePlatformAttachments(ctx context.Context, env map[string]string, root string, local *attachmentStore) error {
	store := local
	if store == nil {
		st, ok, err := s.Modules.GetInstalled(ctx, "s3-storage")
		if err != nil || !ok || st.Status == "not_installed" {
			return err
		}
		if err := s.Modules.RestoreModule(ctx, "s3-storage", func() error { return nil }); err != nil {
			return fmt.Errorf("set up the Backup Storage module: %w", err)
		}
		if store, err = s.attachmentStore(ctx); err != nil || store == nil {
			return err
		}
	}
	all := store.with(env)
	// A module that has only just started needs a moment before it answers.
	var err error
	for range 30 {
		if _, err = s.Docker.Rclone(ctx, webdavBackupNetwork, all, "lsd", store.path, "--retries", "1", "--low-level-retries", "1"); err == nil {
			return s.restoreAttachments(ctx, webdavBackupNetwork, all, root, store.path)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return err
}
