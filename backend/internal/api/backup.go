package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"path"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"it-platform/backend/internal/db"
	"it-platform/backend/internal/syslog"
)

// webdavBackupNetwork is the docker network the throwaway rclone
// container needs to be on to resolve internal addresses — our own
// Garage bucket for a local destination, harmless (just unused) for a
// real AWS one.
const webdavBackupNetwork = "it-platform-edge"

type BackupConfig struct {
	Destination        string `json:"destination"` // "local" or "aws"
	AWSAccessKeyID     string `json:"aws_access_key_id"`
	AWSSecretAccessKey string `json:"aws_secret_access_key"`
	AWSBucket          string `json:"aws_bucket"`
	AWSRegion          string `json:"aws_region"`
	Schedule           string `json:"schedule"` // "off", "daily", "weekly"
}

func (s *Server) getBackupConfig(ctx context.Context) (BackupConfig, error) {
	var c BackupConfig
	err := s.DB.QueryRow(ctx, `
		SELECT destination, aws_access_key_id, aws_secret_access_key, aws_bucket, aws_region, schedule
		FROM backup_config WHERE id = true
	`).Scan(&c.Destination, &c.AWSAccessKeyID, &c.AWSSecretAccessKey, &c.AWSBucket, &c.AWSRegion, &c.Schedule)
	if err != nil {
		// No row yet — nobody has touched the settings. Backups are on by
		// default (daily): a backup that has to be remembered gets forgotten.
		// (They still need the Backup Storage module, or an AWS destination.)
		return BackupConfig{Destination: "local", Schedule: "daily"}, nil
	}
	return c, nil
}

func (s *Server) saveBackupConfig(ctx context.Context, c BackupConfig) error {
	_, err := s.DB.Exec(ctx, `
		INSERT INTO backup_config (id, destination, aws_access_key_id, aws_secret_access_key, aws_bucket, aws_region, schedule)
		VALUES (true, $1, $2, $3, $4, $5, $6)
		ON CONFLICT (id) DO UPDATE SET
			destination = $1, aws_access_key_id = $2, aws_secret_access_key = $3,
			aws_bucket = $4, aws_region = $5, schedule = $6
	`, c.Destination, c.AWSAccessKeyID, c.AWSSecretAccessKey, c.AWSBucket, c.AWSRegion, c.Schedule)
	return err
}

// rcloneRemote resolves the currently-configured backup destination into
// the env vars rclone needs (no config file — everything via
// RCLONE_CONFIG_BACKUP_*) and the "backup:<bucket>" remote root; callers
// add "/webdav" or "/platform/..." beneath it. Shared by both directions since the
// destination is the same either way — only which side of `rclone copy`
// it lands on differs.
func (s *Server) rcloneRemote(ctx context.Context) (env map[string]string, remotePath string, err error) {
	cfg, err := s.getBackupConfig(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("load backup config: %w", err)
	}

	switch cfg.Destination {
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
		}
		return env, "backup:" + cfg.AWSBucket, nil
	default: // "local"
		s3Status, ok, err := s.Modules.GetInstalled(ctx, "s3-storage")
		if err != nil || !ok || s3Status.Status != "running" {
			return nil, "", fmt.Errorf("install the Backup Storage module first")
		}
		endpoint := "http://" + s.Modules.ServiceAddr("s3-storage", "garage", 3900)
		env = map[string]string{
			"RCLONE_CONFIG_BACKUP_TYPE":              "s3",
			"RCLONE_CONFIG_BACKUP_PROVIDER":          "Other",
			"RCLONE_CONFIG_BACKUP_ACCESS_KEY_ID":     s3Status.Config["access_key"],
			"RCLONE_CONFIG_BACKUP_SECRET_ACCESS_KEY": s3Status.Config["secret_key"],
			"RCLONE_CONFIG_BACKUP_ENDPOINT":          endpoint,
			"RCLONE_CONFIG_BACKUP_REGION":            "garage",
		}
		return env, "backup:" + s3Status.Config["default_bucket"], nil
	}
}

// runStaleAfter is how long a run still marked "running" is believed. A
// backup of a large file share can take hours; past this the record is
// presumed left over from a crash and no longer blocks a new run.
const runStaleAfter = 12 * time.Hour

// errRunInProgress is returned when a backup or restore is already going.
var errRunInProgress = fmt.Errorf("a backup or restore is already running — wait for it to finish")

// runInProgress reports whether a backup or restore is currently running.
func (s *Server) runInProgress(ctx context.Context) bool {
	var busy bool
	err := s.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM backup_runs WHERE status = 'running' AND started_at > now() - $1::interval)`,
		fmt.Sprintf("%d seconds", int(runStaleAfter.Seconds()))).Scan(&busy)
	return err == nil && busy
}

func (s *Server) startRun(ctx context.Context, kind string) (finish func(status string, cause error), ok bool) {
	// Two runs at once would fight over the same files and the same dump:
	// a second "Back up now" click, a scheduled run landing on a manual one,
	// or a restore started while a backup is still going.
	s.runMu.Lock()
	defer s.runMu.Unlock()
	if s.runInProgress(ctx) {
		log.Printf("%s: not started — %v", kind, errRunInProgress)
		return nil, false
	}
	var runID int
	err := s.DB.QueryRow(ctx, `INSERT INTO backup_runs (kind, status) VALUES ($1, 'running') RETURNING id`, kind).Scan(&runID)
	if err != nil {
		log.Printf("%s: record run start: %v", kind, err)
		return nil, false
	}
	return func(status string, cause error) {
		msg := ""
		if cause != nil {
			msg = cause.Error()
			if len(msg) > 2000 {
				msg = msg[:2000] // rclone -v output can be long; keep it readable
			}
		}
		if cause != nil {
			syslog.Error("platform", "%s finished with status %s: %s", kind, status, msg)
		} else {
			syslog.Info("platform", "%s finished: %s", kind, status)
		}
		if _, err := s.DB.Exec(ctx, `UPDATE backup_runs SET finished_at = now(), status = $2, error_message = $3 WHERE id = $1`, runID, status, msg); err != nil {
			log.Printf("%s: record run finish: %v", kind, err)
		}
	}, true
}

// platformDumpPath is where the Postgres dump lives under the remote root;
// module volumes sit beside it at platform/<module>/<volume key>.
const platformDumpPath = "/platform/db.dump"

// Tables a restore must never touch: the history and
// settings of the very backup system being used to restore, and the audit
// log (a restore must never rewind the record of who did what).
var backupKeepTables = []string{"backup_runs", "backup_runs_id_seq", "backup_config", "audit_log", "audit_log_id_seq"}

// runBackup copies everything worth keeping to the destination: the WebDAV
// files, a dump of the platform database, and the data volumes modules
// opted in to. Always `copy`, never sync — see docker.Client.RunRcloneCopy
// for why. Each part is attempted even if an earlier one failed, and the
// run is recorded as an error listing what didn't make it, so one broken
// module can't silently stop the rest being protected. The attempt is
// recorded in backup_runs regardless of outcome so the panel can show real
// history, not just "it's running."
// destinationReachable fails within seconds, with a plain message, when the
// backup storage can't be reached (its module stopped, wrong address, no
// network). Without it rclone keeps retrying for a very long time, the run
// stays "running" and every later run is refused.
func (s *Server) destinationReachable(ctx context.Context, env map[string]string, root string) error {
	i := strings.Index(root, ":")
	if i < 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	if _, err := s.Docker.Rclone(ctx, webdavBackupNetwork, env, "lsd", root[:i+1],
		"--contimeout", "10s", "--timeout", "20s", "--retries", "1", "--low-level-retries", "1"); err != nil {
		return fmt.Errorf("can't reach the backup storage — is its module running, and are the address and keys right? (%v)", err)
	}
	return nil
}

func (s *Server) runBackup(ctx context.Context) {
	finish, ok := s.startRun(ctx, "backup")
	if !ok {
		return
	}

	env, root, err := s.rcloneRemote(ctx)
	if err != nil {
		finish("error", err)
		return
	}
	if err := s.destinationReachable(ctx, env, root); err != nil {
		finish("error", err)
		return
	}

	var failures []string
	fail := func(what string, err error) { failures = append(failures, what+": "+err.Error()) }

	if st, ok, err := s.Modules.GetInstalled(ctx, "fileshare-webdav"); err == nil && ok && st.Status == "running" {
		volume := s.Modules.VolumeName("fileshare-webdav", "webdav_data")
		if _, err := s.Docker.RunRcloneCopy(ctx, volume, false, webdavBackupNetwork, env, "/data", root+"/webdav"); err != nil {
			fail("files", err)
		}
	}

	if err := s.Docker.DumpDatabaseToRemote(ctx, webdavBackupNetwork, s.DatabaseURL, env, root+platformDumpPath, backupKeepTables); err != nil {
		fail("database", err)
	}

	ids, err := s.Modules.InstalledIDs(ctx)
	if err != nil {
		fail("module list", err)
	}
	for _, id := range ids {
		for key, volume := range s.Modules.BackupVolumes(id) {
			if err := s.Docker.BackupVolume(ctx, volume, webdavBackupNetwork, env, root+"/platform/"+id+"/"+key+".tar.gz"); err != nil {
				fail(id+" "+key, err)
			}
		}
	}

	if len(failures) > 0 {
		finish("error", fmt.Errorf("%s", strings.Join(failures, "\n")))
		return
	}
	finish("success", nil)
}

// runRestore copies the other direction, S3 -> WebDAV, and is
// deliberately additive: `rclone copy` only adds/updates files at the
// destination, so restoring can never delete something already in
// WebDAV that isn't in the backup (e.g. a file created since the last
// backup ran) — safe to click without a "this will wipe X" warning.
func (s *Server) runRestore(ctx context.Context) {
	finish, ok := s.startRun(ctx, "restore")
	if !ok {
		return
	}

	webdavStatus, ok, err := s.Modules.GetInstalled(ctx, "fileshare-webdav")
	if err != nil || !ok || webdavStatus.Status != "running" {
		finish("error", fmt.Errorf("install the fileshare (WebDAV) module first"))
		return
	}
	webdavVolume := s.Modules.VolumeName("fileshare-webdav", "webdav_data")

	env, root, err := s.rcloneRemote(ctx)
	if err != nil {
		finish("error", err)
		return
	}
	if err := s.destinationReachable(ctx, env, root); err != nil {
		finish("error", err)
		return
	}

	// --update: a file that was edited since the backup stays as it is. The
	// point of restoring files is to get back what was lost, not to put
	// yesterday's version over today's work.
	if _, err := s.Docker.RunRcloneCopy(ctx, webdavVolume, true, webdavBackupNetwork, env, root+"/webdav", "/data", "--update"); err != nil {
		finish("error", err)
		return
	}
	// Empty folders don't survive a backup, and every user and group needs
	// theirs to exist before they can save anything.
	s.backfillWebdavFolders(ctx)
	finish("success", nil)
}

// runRestorePlatform is disaster recovery: rebuild this platform from the
// last backup onto a fresh install. Unlike runRestore it is NOT additive —
// the database is replaced by the dump (settings, users, wiki, chat,
// every module's install record), then each module recorded in it is
// reinstalled from its restored config with its data volumes put back
// before it starts. The Backup Storage module is skipped: it holds the
// backup itself and has no data volumes to restore.
func (s *Server) runRestorePlatform(ctx context.Context) {
	finish, ok := s.startRun(ctx, "restore-platform")
	if !ok {
		return
	}

	env, root, err := s.rcloneRemote(ctx)
	if err != nil {
		finish("error", err)
		return
	}
	if err := s.destinationReachable(ctx, env, root); err != nil {
		finish("error", err)
		return
	}

	// The restore replaces the whole database; keep a way back to what's
	// there now, and don't proceed without one.
	if path, err := db.Snapshot(ctx, s.DatabaseURL, s.SnapshotDir, "before-restore"); err != nil {
		finish("error", fmt.Errorf("not restoring: couldn't take a safety snapshot of the current data first: %w", err))
		return
	} else {
		log.Printf("restore: safety snapshot of current data saved to %s", path)
	}

	if err := s.Docker.RestoreDatabaseFromRemote(ctx, webdavBackupNetwork, s.DatabaseURL, env, root+platformDumpPath); err != nil {
		finish("error", fmt.Errorf("restore database: %w", err))
		return
	}

	// The restore swapped the settings under the running process.
	if err := s.Modules.ReloadSettings(ctx); err != nil {
		log.Printf("restore: reload settings: %v", err)
	}

	ids, err := s.Modules.InstalledIDs(ctx)
	if err != nil {
		finish("error", err)
		return
	}
	var failures []string
	for _, id := range ids {
		if id == "s3-storage" {
			continue
		}
		for key, volume := range s.Modules.BackupVolumes(id) {
			// Creates the volume if the module has never run on this host.
			if err := s.Docker.RestoreVolume(ctx, volume, webdavBackupNetwork, env, root+"/platform/"+id+"/"+key+".tar.gz"); err != nil {
				failures = append(failures, id+" "+key+": "+err.Error())
			}
		}
		if id == "fileshare-webdav" {
			volume := s.Modules.VolumeName(id, "webdav_data")
			if _, err := s.Docker.RunRcloneCopy(ctx, volume, true, webdavBackupNetwork, env, root+"/webdav", "/data"); err != nil {
				failures = append(failures, "files: "+err.Error())
			}
		}
		if err := s.Modules.Reinstall(ctx, id); err != nil {
			failures = append(failures, id+": "+err.Error())
		}
	}
	s.backfillWebdavFolders(ctx)
	if len(failures) > 0 {
		finish("error", fmt.Errorf("%s", strings.Join(failures, "\n")))
		return
	}
	finish("success", nil)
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
	time.AfterFunc(2*time.Minute, func() { s.maybeRunScheduledBackup(ctx) })
	ticker := time.NewTicker(1 * time.Hour)
	go func() {
		defer ticker.Stop()
		for range ticker.C {
			s.maybeRunScheduledBackup(ctx)
		}
	}()
}

// backupStorageMissing is true when backups go to the platform's own storage
// (the default) but that module isn't installed and running.
func (s *Server) backupStorageMissing(ctx context.Context, cfg BackupConfig) bool {
	if cfg.Destination == "aws" {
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
	go s.runBackup(context.Background())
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
		cfg.AWSSecretAccessKey = "" // never echo the secret back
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
		if in.Body.Destination != "local" && in.Body.Destination != "aws" {
			return nil, huma.Error400BadRequest(`destination must be "local" or "aws"`)
		}
		if in.Body.Schedule != "off" && in.Body.Schedule != "daily" && in.Body.Schedule != "weekly" {
			return nil, huma.Error400BadRequest(`schedule must be "off", "daily", or "weekly"`)
		}
		// A blank secret in the request means "keep the existing one" —
		// the get endpoint never echoes it back, so the form can't
		// round-trip it otherwise.
		if in.Body.Destination == "aws" && in.Body.AWSSecretAccessKey == "" {
			existing, err := s.getBackupConfig(ctx)
			if err == nil {
				in.Body.AWSSecretAccessKey = existing.AWSSecretAccessKey
			}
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
		if s.runInProgress(ctx) {
			return nil, huma.Error409Conflict(errRunInProgress.Error())
		}
		go s.runBackup(context.Background())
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
		if s.runInProgress(ctx) {
			return nil, huma.Error409Conflict(errRunInProgress.Error())
		}
		go s.runRestore(context.Background())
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
		if s.runInProgress(ctx) {
			return nil, huma.Error409Conflict(errRunInProgress.Error())
		}
		go s.runRestorePlatform(context.Background())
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
		env, root, err := s.rcloneRemote(ctx)
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		raw, err := s.Docker.Rclone(ctx, webdavBackupNetwork, env, "lsjson", root+"/webdav/"+dir)
		if err != nil {
			// A folder that isn't in the backup (or no backup yet) reads the
			// same as an empty one.
			return &BrowseBackupOutput{Body: struct {
				Path    string            `json:"path"`
				Entries []BackupFileEntry `json:"entries"`
			}{Path: dir, Entries: []BackupFileEntry{}}}, nil
		}
		var listed []struct {
			Name    string
			IsDir   bool
			Size    int64
			ModTime string
		}
		if err := json.Unmarshal([]byte(raw), &listed); err != nil {
			return nil, internalError("read backup listing", err)
		}
		out := &BrowseBackupOutput{}
		out.Body.Path = dir
		out.Body.Entries = []BackupFileEntry{}
		for _, e := range listed {
			out.Body.Entries = append(out.Body.Entries, BackupFileEntry{Name: e.Name, IsDir: e.IsDir, Size: e.Size, ModTime: e.ModTime})
		}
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
		if s.runInProgress(ctx) {
			return nil, huma.Error409Conflict(errRunInProgress.Error())
		}
		status, ok, err := s.Modules.GetInstalled(ctx, "fileshare-webdav")
		if err != nil || !ok || status.Status != "running" {
			return nil, huma.Error400BadRequest("the file share isn't running")
		}
		env, root, err := s.rcloneRemote(ctx)
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		volume := s.Modules.VolumeName("fileshare-webdav", "webdav_data")
		// A file restores into its own folder; a folder into itself. Asking
		// for the folder listing first tells the two apart.
		src, dst := root+"/webdav/"+target, "/data/"+target
		if listing, err := s.Docker.Rclone(ctx, webdavBackupNetwork, env, "lsjson", "--files-only", "--no-modtime", "--no-mimetype", root+"/webdav/"+path.Dir(target)); err == nil {
			var files []struct{ Name string }
			if json.Unmarshal([]byte(listing), &files) == nil {
				for _, f := range files {
					if f.Name == path.Base(target) {
						dst = "/data/" + path.Dir(target) // copying one file: destination is its folder
						if path.Dir(target) == "." {
							dst = "/data"
						}
					}
				}
			}
		}
		if _, err := s.Docker.RunRcloneCopy(ctx, volume, true, webdavBackupNetwork, env, src, dst, "--update"); err != nil {
			return nil, internalError("restore from backup", err)
		}
		s.backfillWebdavFolders(ctx)
		syslog.Info("platform", "Restored %q from the backup into the file share", target)
		out := &ModuleActionOutput{}
		out.Body.Success = true
		return out, nil
	})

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
