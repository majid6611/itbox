package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"it-platform/backend/internal/db"
	"it-platform/backend/internal/docker"
	"it-platform/backend/internal/syslog"
)

// webdavBackupNetwork is the docker network the throwaway rclone
// container needs to be on to resolve internal addresses — our own
// Garage bucket for a local destination, harmless (just unused) for a
// real AWS one.
const webdavBackupNetwork = "it-platform-edge"

type BackupConfig struct {
	Destination        string `json:"destination"` // "local", "aws" or "sftp"
	AWSAccessKeyID     string `json:"aws_access_key_id"`
	AWSSecretAccessKey string `json:"aws_secret_access_key"`
	AWSBucket          string `json:"aws_bucket"`
	AWSRegion          string `json:"aws_region"`
	SFTPHost           string `json:"sftp_host"`
	SFTPPort           int    `json:"sftp_port"`
	SFTPUser           string `json:"sftp_user"`
	SFTPPassword       string `json:"sftp_password"`
	SFTPPath           string `json:"sftp_path"`
	// SFTPHostKey is the server key saved when the settings were saved (set by
	// the server, never read from the request). The fingerprint is for display.
	SFTPHostKey     string `json:"-"`
	SFTPFingerprint string `json:"sftp_fingerprint,omitempty"`
	Schedule        string `json:"schedule"` // "off", "daily", "weekly"
}

func (s *Server) getBackupConfig(ctx context.Context) (BackupConfig, error) {
	var c BackupConfig
	err := s.DB.QueryRow(ctx, `
		SELECT destination, aws_access_key_id, aws_secret_access_key, aws_bucket, aws_region,
			sftp_host, sftp_port, sftp_user, sftp_password, sftp_path, sftp_host_key, schedule
		FROM backup_config WHERE id = true
	`).Scan(&c.Destination, &c.AWSAccessKeyID, &c.AWSSecretAccessKey, &c.AWSBucket, &c.AWSRegion,
		&c.SFTPHost, &c.SFTPPort, &c.SFTPUser, &c.SFTPPassword, &c.SFTPPath, &c.SFTPHostKey, &c.Schedule)
	if errors.Is(err, pgx.ErrNoRows) {
		// No row yet — nobody has touched the settings. Backups are on by
		// default (daily): a backup that has to be remembered gets forgotten.
		// (They still need the Backup Storage module, or an AWS destination.)
		return BackupConfig{Destination: "local", SFTPPort: 22, Schedule: "daily"}, nil
	}
	c.SFTPFingerprint = fingerprintOf(c.SFTPHostKey)
	return c, err
}

func (s *Server) saveBackupConfig(ctx context.Context, c BackupConfig) error {
	_, err := s.DB.Exec(ctx, `
		INSERT INTO backup_config (id, destination, aws_access_key_id, aws_secret_access_key, aws_bucket, aws_region,
			sftp_host, sftp_port, sftp_user, sftp_password, sftp_path, sftp_host_key, schedule)
		VALUES (true, $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		ON CONFLICT (id) DO UPDATE SET
			destination = $1, aws_access_key_id = $2, aws_secret_access_key = $3,
			aws_bucket = $4, aws_region = $5, sftp_host = $6, sftp_port = $7, sftp_user = $8,
			sftp_password = $9, sftp_path = $10, sftp_host_key = $11, schedule = $12
	`, c.Destination, c.AWSAccessKeyID, c.AWSSecretAccessKey, c.AWSBucket, c.AWSRegion,
		c.SFTPHost, c.SFTPPort, c.SFTPUser, c.SFTPPassword, c.SFTPPath, c.SFTPHostKey, c.Schedule)
	return err
}

// destinationRemote resolves the currently-configured backup destination into
// the env vars rclone needs (no config file — everything via
// RCLONE_CONFIG_BACKUP_*) and the "backup:<bucket>" remote root; callers
// add "/webdav" or "/platform/..." beneath it. Shared by both directions since the
// destination is the same either way — only which side of `rclone copy`
// it lands on differs.
func (s *Server) destinationRemote(ctx context.Context) (env map[string]string, remotePath string, err error) {
	cfg, err := s.getBackupConfig(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("load backup config: %w", err)
	}

	switch cfg.Destination {
	case "sftp":
		return s.sftpRemote(ctx, cfg)
	case "aws":
		if cfg.AWSAccessKeyID == "" || cfg.AWSSecretAccessKey == "" || cfg.AWSBucket == "" {
			return nil, "", fmt.Errorf("AWS backup isn't fully configured yet — set access key, secret key, and bucket in Settings")
		}
		env = map[string]string{
			"RCLONE_CONFIG_BACKUP_TYPE":              "s3",
			"RCLONE_CONFIG_BACKUP_PROVIDER":          "AWS",
			"RCLONE_CONFIG_BACKUP_ACCESS_KEY_ID":     cfg.AWSAccessKeyID,
			"RCLONE_CONFIG_BACKUP_SECRET_ACCESS_KEY": cfg.AWSSecretAccessKey,
			"RCLONE_CONFIG_BACKUP_REGION":            cfg.AWSRegion,
			// The bucket is the customer's own and already exists; a key limited
			// to it isn't allowed to create buckets, which rclone otherwise tries.
			"RCLONE_CONFIG_BACKUP_NO_CHECK_BUCKET": "true",
		}
		return env, "backup:" + cfg.AWSBucket, nil
	default: // "local"
		s3Status, ok, err := s.Modules.GetInstalled(ctx, "s3-storage")
		if err != nil || !ok || s3Status.Status != "running" {
			return nil, "", fmt.Errorf("install the Backup Storage module first")
		}
		env = s.garageEnv("BACKUP", s3Status.Config)
		return env, "backup:" + s3Status.Config["default_bucket"], nil
	}
}

// reserveRun protects even very long transfers and single-file restores.
// Reserve before acknowledging the HTTP request, not inside the goroutine.
func (s *Server) reserveRun() (func(), error) {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	if s.stopping || (s.workers != nil && s.workers.Err() != nil) {
		return nil, huma.Error503ServiceUnavailable("the platform is stopping")
	}
	if s.runDone != nil {
		return nil, huma.Error409Conflict("a backup or restore is already running — wait for it to finish")
	}
	s.runDone = make(chan struct{})
	return func() {
		s.runMu.Lock()
		defer s.runMu.Unlock()
		close(s.runDone)
		s.runDone = nil
	}, nil
}

// WaitForTransfers prevents new runs while the last job records its outcome.
func (s *Server) WaitForTransfers(ctx context.Context) error {
	s.runMu.Lock()
	s.stopping = true
	done := s.runDone
	s.runMu.Unlock()
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Server) startRun(ctx context.Context, kind string, run func(context.Context) error) error {
	release, err := s.reserveRun()
	if err != nil {
		return err
	}
	var id int
	if err := s.DB.QueryRow(ctx, `INSERT INTO backup_runs (kind, status) VALUES ($1, 'running') RETURNING id`, kind).Scan(&id); err != nil {
		release()
		return internalError("record run start", err)
	}
	worker := s.workerContext()
	go func() {
		defer release()
		cause := run(worker)
		status, msg := "success", ""
		if cause != nil {
			status = "error"
			msg = strings.ToValidUTF8(cause.Error(), "?")
			if len(msg) > 2000 {
				msg = strings.ToValidUTF8(msg[:2000], "")
			}
		}
		// Cancellation ends the transfer, but its outcome still needs saving.
		finish, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := s.DB.Exec(finish, `UPDATE backup_runs SET finished_at=now(), status=$2, error_message=$3 WHERE id=$1`, id, status, msg); err != nil {
			log.Printf("%s: record run finish: %v", kind, err)
		}
		if cause != nil {
			syslog.Error("platform", "%s finished with status %s: %s", kind, status, msg)
		} else {
			syslog.Info("platform", "%s finished: %s", kind, status)
		}
	}()
	return nil
}

// platformDumpPath is where the Postgres dump lives under the remote root;
// module volumes sit beside it at platform/<module>/<volume key>.
const platformDumpPath = "/platform/db.dump"

// destinationReachable fails within seconds, with a plain message, when the
// backup storage can't be reached (its module stopped, wrong address, no
// network). Without it rclone keeps retrying for a very long time, the run
// stays "running" and every later run is refused.
func (s *Server) destinationReachable(ctx context.Context, env map[string]string, root string) error {
	if !strings.Contains(root, ":") {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	// List the bucket itself, not the account's bucket list: a key limited to
	// one bucket (the safe way to set up AWS) isn't allowed to list them all.
	// An SFTP folder may not exist yet on the first backup: make it (harmless
	// when it is already there) and that proves the login and the folder work.
	check := "lsd"
	if env["RCLONE_CONFIG_BACKUP_TYPE"] == "sftp" {
		check = "mkdir"
	}
	if _, err := s.Docker.Rclone(ctx, webdavBackupNetwork, env, check, root,
		"--contimeout", "10s", "--timeout", "20s", "--retries", "1", "--low-level-retries", "1"); err != nil {
		return fmt.Errorf("can't reach the backup storage — is its module running, and are the address and keys (or SFTP user, password and folder) right? (%v)", err)
	}
	return nil
}

// runBackup tries each independent part and reports all failures.
func (s *Server) runBackup(ctx context.Context) error {
	env, root, err := s.rcloneRemote(ctx)
	if err != nil {
		return err
	}
	if err := s.destinationReachable(ctx, env, root); err != nil {
		return err
	}

	var failures []string
	fail := func(what string, err error) { failures = append(failures, what+": "+err.Error()) }

	if st, ok, err := s.Modules.GetInstalled(ctx, "fileshare-webdav"); err != nil {
		fail("check file storage", err)
	} else if ok && st.Status != "not_installed" {
		volume := s.Modules.VolumeName("fileshare-webdav", "webdav_data")
		if err := s.backupFiles(ctx, volume, webdavBackupNetwork, env, root, time.Now()); err != nil {
			fail("files", err)
		}
	}

	if err := s.Docker.DumpDatabaseToRemote(ctx, webdavBackupNetwork, s.DatabaseURL, env, root+platformDumpPath); err != nil {
		fail("database", err)
	}

	if store, err := s.attachmentStore(ctx); err != nil {
		fail("wiki and chat attachments", err)
	} else if store != nil {
		if err := s.backupAttachments(ctx, webdavBackupNetwork, store.with(env), store.path, root); err != nil {
			fail("wiki and chat attachments", err)
		}
	}

	ids, err := s.Modules.InstalledIDs(ctx)
	if err != nil {
		fail("module list", err)
	}
	for _, id := range ids {
		for key, volume := range s.Modules.BackupVolumes(id) {
			engine, err := s.Modules.DockerFor(ctx, id)
			if err == nil {
				err = engine.BackupVolume(ctx, volume, webdavBackupNetwork, env, root+"/platform/"+id+"/"+key+".tar.gz")
			}
			if err != nil {
				fail(id+" "+key, err)
			}
		}
	}

	if len(failures) > 0 {
		return fmt.Errorf("%s", strings.Join(failures, "\n"))
	}
	return nil
}

// runRestore copies the other direction, S3 -> WebDAV, and is
// deliberately additive: `rclone copy` only adds/updates files at the
// destination, so restoring can never delete something already in
// WebDAV that isn't in the backup (e.g. a file created since the last
// backup ran) — safe to click without a "this will wipe X" warning.
func (s *Server) runRestore(ctx context.Context) error {
	webdavStatus, ok, err := s.Modules.GetInstalled(ctx, "fileshare-webdav")
	if err != nil || !ok || webdavStatus.Status != "running" {
		return fmt.Errorf("install the fileshare (WebDAV) module first")
	}
	webdavVolume := s.Modules.VolumeName("fileshare-webdav", "webdav_data")

	env, root, err := s.readRemote(ctx)
	if err != nil {
		return err
	}
	if err := s.destinationReachable(ctx, env, root); err != nil {
		return err
	}

	// --update: a file that was edited since the backup stays as it is. The
	// point of restoring files is to get back what was lost, not to put
	// yesterday's version over today's work.
	if err := s.restoreFiles(ctx, webdavVolume, webdavBackupNetwork, env, root+"/webdav", ""); err != nil {
		return err
	}
	// Empty folders don't survive a backup, and every user and group needs
	// theirs to exist before they can save anything.
	s.backfillWebdavFolders(ctx)
	return nil
}

var errBackupEntryMissing = errors.New("backup entry missing")

func (s *Server) listBackup(ctx context.Context, network string, env map[string]string, root, dir string) ([]BackupFileEntry, error) {
	raw, err := s.Docker.Rclone(ctx, network, env, "lsjson", "--no-mimetype", path.Join(root, dir))
	if err != nil {
		return nil, err
	}
	var listed []struct {
		Name    string
		IsDir   bool
		Size    int64
		ModTime string
	}
	if err := json.Unmarshal([]byte(raw), &listed); err != nil {
		return nil, err
	}
	entries := make([]BackupFileEntry, 0, len(listed))
	for _, e := range listed {
		entries = append(entries, BackupFileEntry{Name: e.Name, IsDir: e.IsDir, Size: e.Size, ModTime: e.ModTime})
	}
	return entries, nil
}

// A blank target restores the whole share. For selections, resolve the
// destination from a fresh listing before allowing rclone to write anything.
func (s *Server) restoreFiles(ctx context.Context, volume, network string, env map[string]string, root, target string) error {
	dst := path.Join("/data", target)
	if target != "" {
		entries, err := s.listBackup(ctx, network, env, root, path.Dir(target))
		if err != nil {
			return err
		}
		found := false
		for _, e := range entries {
			if e.Name == path.Base(target) {
				if found {
					return fmt.Errorf("ambiguous backup entry %q", target)
				}
				found = true
				if !e.IsDir {
					dst = path.Dir(dst)
				}
			}
		}
		if !found {
			return errBackupEntryMissing
		}
	}
	_, err := s.Docker.RunRcloneCopy(ctx, volume, true, network, env, path.Join(root, target), dst, "--update")
	return err
}

// runRestorePlatform is disaster recovery: rebuild this platform from the
// last backup onto a fresh install. Unlike runRestore it is NOT additive —
// the database is replaced by the dump (settings, users, wiki, chat,
// every module's install record), then each module recorded in it is
// reinstalled from its restored config with its data volumes put back
// before it starts. The Backup Storage module has no data volumes to restore;
// the wiki and chat attachments in it are handled separately.
func (s *Server) runRestorePlatform(ctx context.Context) error {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	env, root, err := s.readRemote(ctx)
	if err != nil {
		return err
	}
	if err := s.destinationReachable(ctx, env, root); err != nil {
		return err
	}

	// When backups live in the platform's own storage, the module running now
	// is the one holding them; its keys must be read before the database (and
	// the settings saying where backups are) is replaced.
	cfg, err := s.getBackupConfig(ctx)
	if err != nil {
		return err
	}
	var localStore *attachmentStore
	if cfg.Destination == "local" {
		if localStore, err = s.attachmentStore(ctx); err != nil {
			return err
		}
	}

	// The restore replaces the whole database; keep a way back to what's
	// there now, and don't proceed without one.
	if path, err := db.Snapshot(ctx, s.DatabaseURL, s.SnapshotDir, "before-restore"); err != nil {
		return fmt.Errorf("not restoring: couldn't take a safety snapshot of the current data first: %w", err)
	} else {
		log.Printf("restore: safety snapshot of current data saved to %s", path)
	}

	if err := s.Docker.RestoreDatabaseFromRemote(ctx, webdavBackupNetwork, s.DatabaseURL, env, root+platformDumpPath); err != nil {
		return fmt.Errorf("restore database: %w", err)
	}

	// The restore swapped the settings under the running process.
	if err := s.Modules.ReloadSettings(ctx); err != nil {
		return fmt.Errorf("restore: reload settings: %w", err)
	}
	// The list of second servers came back with the database.
	if s.Servers != nil {
		if err := s.Servers.Publish(ctx); err != nil {
			return fmt.Errorf("restore: reconnect the servers: %w", err)
		}
	}

	ids, err := s.Modules.InstalledIDs(ctx)
	if err != nil {
		return err
	}
	var failures []string
	if err := s.restorePlatformAttachments(ctx, env, root, localStore); err != nil {
		failures = append(failures, "wiki and chat attachments: "+err.Error())
	}
	filesRestored := false
	for _, id := range ids {
		if id == "s3-storage" {
			continue
		}
		err := s.Modules.RestoreModule(ctx, id, func() error {
			for key, volume := range s.Modules.BackupVolumes(id) {
				engine, err := s.Modules.DockerFor(ctx, id)
				if err == nil {
					err = engine.RestoreVolume(ctx, volume, webdavBackupNetwork, env, root+"/platform/"+id+"/"+key+".tar.gz")
				}
				if err != nil {
					return fmt.Errorf("%s: %w", key, err)
				}
			}
			if id == "fileshare-webdav" {
				volume := s.Modules.VolumeName(id, "webdav_data")
				if _, err := s.Docker.RunRcloneCopy(ctx, volume, true, webdavBackupNetwork, env, root+"/webdav", "/data"); err != nil {
					return fmt.Errorf("files: %w", err)
				}
			}
			return nil
		})
		if err != nil {
			failures = append(failures, id+": "+err.Error())
		} else if id == "fileshare-webdav" {
			filesRestored = true
		}
	}
	if filesRestored {
		s.backfillWebdavFolders(ctx)
	}
	if err := s.reconnectGateway(ctx); err != nil {
		failures = append(failures, "VPN access to private tools: "+err.Error())
	}
	if len(failures) > 0 {
		return fmt.Errorf("%s", strings.Join(failures, "\n"))
	}
	return nil
}

// startBackupScheduler checks once an hour whether a scheduled backup is
// due — coarse but simple, matching the daily/weekly granularity a small
// company actually needs. Not a real cron daemon: no extra dependency for
// something this infrequent.
func (s *Server) startBackupScheduler(ctx context.Context) {
	// Runs are goroutines of this process, so any row still "running" at
	// startup belongs to a run that died with the previous process.
	if _, err := s.DB.Exec(ctx, `UPDATE backup_runs SET finished_at = now(), status = 'error', error_message = 'Interrupted: the platform restarted during this run' WHERE status = 'running'`); err != nil {
		log.Printf("backup: clear interrupted runs: %v", err)
	}
	// Also check shortly after startup: a server that is restarted often, or
	// only switched on part of the day, might never live to see an hourly tick.
	go func() {
		first := time.NewTimer(2 * time.Minute)
		defer first.Stop()
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-first.C:
			case <-ticker.C:
			}
			s.maybeRunScheduledBackup(ctx)
		}
	}()
}

// backupStorageMissing is true when backups go to the platform's own storage
// (the default) but that module isn't installed and running.
func (s *Server) backupStorageMissing(ctx context.Context, cfg BackupConfig) bool {
	if cfg.Destination != "local" {
		return false
	}
	st, ok, err := s.Modules.GetInstalled(ctx, "s3-storage")
	return err == nil && (!ok || st.Status != "running")
}

func (s *Server) maybeRunScheduledBackup(ctx context.Context) {
	cfg, err := s.getBackupConfig(ctx)
	if err != nil || cfg.Schedule == "off" {
		return
	}
	// On a fresh install the default destination (the Backup Storage module)
	// isn't installed yet. Trying anyway would only record a failed backup and
	// raise an alarm; the Dashboard's "no backup yet" note says what to do.
	if s.backupStorageMissing(ctx, cfg) {
		return
	}
	interval := 24 * time.Hour
	if cfg.Schedule == "weekly" {
		interval = 7 * 24 * time.Hour
	}

	var lastRun time.Time
	err = s.DB.QueryRow(ctx, `SELECT started_at FROM backup_runs WHERE kind = 'backup' ORDER BY started_at DESC LIMIT 1`).Scan(&lastRun)
	if err == nil && time.Since(lastRun) < interval {
		return
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		log.Printf("backup: check last run: %v", err)
		return
	}
	if err := s.startRun(ctx, "backup", s.runBackup); err != nil {
		log.Printf("scheduled backup: %v", err)
	}
}

type GetBackupConfigInput struct {
	SessionToken string `cookie:"itp_session"`
}

type GetBackupConfigOutput struct {
	Body BackupConfig
}

type SetBackupConfigInput struct {
	SessionToken string `cookie:"itp_session"`
	Body         BackupConfig
}

type BackupRunOut struct {
	Kind         string  `json:"kind"`
	StartedAt    string  `json:"started_at"`
	FinishedAt   *string `json:"finished_at,omitempty"`
	Status       string  `json:"status"`
	ErrorMessage *string `json:"error_message,omitempty"`
}

type ListBackupRunsInput struct {
	SessionToken string `cookie:"itp_session"`
}

type ListBackupRunsOutput struct {
	Body struct {
		Runs []BackupRunOut `json:"runs"`
	}
}

func registerBackup(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "get-backup-config",
		Method:      "GET",
		Path:        "/api/backup/config",
		Summary:     "Get the WebDAV backup destination and schedule",
	}, func(ctx context.Context, in *GetBackupConfigInput) (*GetBackupConfigOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		cfg, err := s.getBackupConfig(ctx)
		if err != nil {
			return nil, internalError("load backup config", err)
		}
		cfg.AWSSecretAccessKey = "" // never echo the secrets back
		cfg.SFTPPassword = ""
		out := &GetBackupConfigOutput{Body: cfg}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "set-backup-config",
		Method:      "POST",
		Path:        "/api/backup/config",
		Summary:     "Set the WebDAV backup destination and schedule",
	}, func(ctx context.Context, in *SetBackupConfigInput) (*ModuleActionOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		if in.Body.Destination != "local" && in.Body.Destination != "aws" && in.Body.Destination != "sftp" {
			return nil, huma.Error400BadRequest(`destination must be "local", "aws" or "sftp"`)
		}
		if in.Body.Schedule != "off" && in.Body.Schedule != "daily" && in.Body.Schedule != "weekly" {
			return nil, huma.Error400BadRequest(`schedule must be "off", "daily", or "weekly"`)
		}
		// A blank secret in the request means "keep the existing one" —
		// the get endpoint never echoes it back, so the form can't
		// round-trip it otherwise.
		if in.Body.Destination == "aws" && in.Body.AWSSecretAccessKey == "" {
			existing, err := s.getBackupConfig(ctx)
			if err != nil {
				return nil, internalError("load existing backup settings", err)
			}
			in.Body.AWSSecretAccessKey = existing.AWSSecretAccessKey
		}
		if in.Body.Destination != "sftp" {
			// Keep the saved SFTP password and server key while another
			// destination is chosen, so switching back doesn't lose them.
			existing, err := s.getBackupConfig(ctx)
			if err != nil {
				return nil, internalError("load existing backup settings", err)
			}
			in.Body.SFTPPassword, in.Body.SFTPHostKey = existing.SFTPPassword, existing.SFTPHostKey
		}
		if in.Body.Destination == "sftp" {
			if in.Body.SFTPPassword == "" {
				existing, err := s.getBackupConfig(ctx)
				if err != nil {
					return nil, internalError("load existing backup settings", err)
				}
				in.Body.SFTPPassword = existing.SFTPPassword
			}
			folder, err := checkSFTPFields(&in.Body)
			if err != nil {
				return nil, err
			}
			in.Body.SFTPPath = folder
			// Saving is the moment the administrator vouches for this server:
			// remember its key, and refuse any other one from now on.
			key, err := fetchSFTPHostKey(ctx, in.Body.SFTPHost, in.Body.SFTPPort)
			if err != nil {
				return nil, huma.Error400BadRequest(fmt.Sprintf("can't reach an SFTP server at %s:%d — check the address and port, and that it's switched on", in.Body.SFTPHost, in.Body.SFTPPort))
			}
			in.Body.SFTPHostKey = hostKeyLine(key)
		}
		if err := s.saveBackupConfig(ctx, in.Body); err != nil {
			return nil, internalError("save backup config", err)
		}
		out := &ModuleActionOutput{}
		out.Body.Success = true
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "run-backup-now",
		Method:      "POST",
		Path:        "/api/backup/run",
		Summary:     "Start a WebDAV backup in the background; poll GET /api/backup/history for status",
	}, func(ctx context.Context, in *GetBackupConfigInput) (*ModuleActionOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		if _, saved, err := s.backupKey(ctx); err != nil {
			return nil, internalError("load the backup key", err)
		} else if !saved {
			return nil, huma.Error400BadRequest("Save your backup key first.")
		}
		if err := s.startRun(ctx, "backup", s.runBackup); err != nil {
			return nil, err
		}
		out := &ModuleActionOutput{}
		out.Body.Success = true
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "run-restore-now",
		Method:      "POST",
		Path:        "/api/backup/restore",
		Summary:     "Restore files from the backup into WebDAV — additive, never deletes anything already there",
	}, func(ctx context.Context, in *GetBackupConfigInput) (*ModuleActionOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		if err := s.startRun(ctx, "restore", s.runRestore); err != nil {
			return nil, err
		}
		out := &ModuleActionOutput{}
		out.Body.Success = true
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "run-restore-platform",
		Method:      "POST",
		Path:        "/api/backup/restore-platform",
		Summary:     "Disaster recovery: replace the platform database and module data with the backup, then reinstall every module",
	}, func(ctx context.Context, in *GetBackupConfigInput) (*ModuleActionOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		if err := s.startRun(ctx, "restore-platform", s.runRestorePlatform); err != nil {
			return nil, err
		}
		out := &ModuleActionOutput{}
		out.Body.Success = true
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "browse-backup-files",
		Method:      "GET",
		Path:        "/api/backup/files",
		Summary:     "List one folder of the backed-up file share, to pick something to restore",
	}, func(ctx context.Context, in *BrowseBackupInput) (*BrowseBackupOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		dir, err := cleanBackupPath(in.Path)
		if err != nil {
			return nil, err
		}
		env, root, err := s.readRemote(ctx)
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		entries, err := s.listBackup(ctx, webdavBackupNetwork, env, root+"/webdav", dir)
		if errors.Is(err, docker.ErrRcloneOutputLimit) {
			return nil, huma.Error400BadRequest("This folder is too large to display. Use Restore files to recover the full share.")
		}
		if err != nil {
			return nil, internalError("Couldn’t read the backup. Check storage access and try again.", err)
		}
		out := &BrowseBackupOutput{}
		out.Body.Path = dir
		out.Body.Entries = entries
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "restore-backup-path",
		Method:      "POST",
		Path:        "/api/backup/restore-path",
		Summary:     "Restore one file or folder from the backup into the file share — never replaces a newer file",
	}, func(ctx context.Context, in *RestorePathInput) (*ModuleActionOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		target, err := cleanBackupPath(in.Body.Path)
		if err != nil {
			return nil, err
		}
		if target == "" {
			return nil, huma.Error400BadRequest("pick a file or folder to restore (use \"Restore files\" for everything)")
		}
		release, err := s.reserveRun()
		if err != nil {
			return nil, err
		}
		defer release()
		status, ok, err := s.Modules.GetInstalled(ctx, "fileshare-webdav")
		if err != nil || !ok || status.Status != "running" {
			return nil, huma.Error400BadRequest("the file share isn't running")
		}
		env, root, err := s.readRemote(ctx)
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		volume := s.Modules.VolumeName("fileshare-webdav", "webdav_data")
		if err := s.restoreFiles(ctx, volume, webdavBackupNetwork, env, root+"/webdav", target); err != nil {
			if errors.Is(err, errBackupEntryMissing) {
				return nil, huma.Error404NotFound("This item is no longer in the backup. Refresh the folder and try again.")
			}
			return nil, internalError("Couldn’t restore this item. Check storage access and try again.", err)
		}
		s.backfillWebdavFolders(ctx)
		syslog.Info("platform", "Restored %q from the backup into the file share", target)
		out := &ModuleActionOutput{}
		out.Body.Success = true
		return out, nil
	})

	s.registerBackupVersions(api)
	s.registerBackupKey(api)

	huma.Register(api, huma.Operation{
		OperationID: "list-backup-runs",
		Method:      "GET",
		Path:        "/api/backup/history",
		Summary:     "List recent backup and restore attempts",
	}, func(ctx context.Context, in *ListBackupRunsInput) (*ListBackupRunsOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		rows, err := s.DB.Query(ctx, `
			SELECT kind, started_at, finished_at, status, error_message
			FROM backup_runs ORDER BY started_at DESC LIMIT 20
		`)
		if err != nil {
			return nil, internalError("list backup runs", err)
		}
		defer rows.Close()
		out := &ListBackupRunsOutput{}
		for rows.Next() {
			var r BackupRunOut
			var startedAt time.Time
			var finishedAt *time.Time
			if err := rows.Scan(&r.Kind, &startedAt, &finishedAt, &r.Status, &r.ErrorMessage); err != nil {
				return nil, internalError("scan backup run", err)
			}
			r.StartedAt = startedAt.Format(time.RFC3339)
			if finishedAt != nil {
				f := finishedAt.Format(time.RFC3339)
				r.FinishedAt = &f
			}
			out.Body.Runs = append(out.Body.Runs, r)
		}
		return out, nil
	})
}

type BackupFileEntry struct {
	Name    string `json:"name"`
	IsDir   bool   `json:"is_dir"`
	Size    int64  `json:"size"`
	ModTime string `json:"mod_time"`
}

type BrowseBackupInput struct {
	SessionToken string `cookie:"itp_session"`
	Path         string `query:"path"`
}

type BrowseBackupOutput struct {
	Body struct {
		Path    string            `json:"path"`
		Entries []BackupFileEntry `json:"entries"`
	}
}

type RestorePathInput struct {
	SessionToken string `cookie:"itp_session"`
	Body         struct {
		Path string `json:"path"`
	}
}

// cleanBackupPath turns a path typed or clicked in the browser into a
// relative one that can't leave the backed-up file share: no leading slash,
// no "." or ".." parts, no control characters, no colon (which rclone could
// read as the start of another remote).
func cleanBackupPath(raw string) (string, error) {
	p := strings.Trim(strings.TrimSpace(raw), "/")
	if p == "" {
		return "", nil
	}
	if len(p) > 1000 {
		return "", huma.Error400BadRequest("that path is too long")
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." {
			return "", huma.Error400BadRequest("that isn't a valid path")
		}
		for _, r := range part {
			if r < 0x20 || r == 0x7f || r == ':' {
				return "", huma.Error400BadRequest("that isn't a valid path")
			}
		}
	}
	return p, nil
}
