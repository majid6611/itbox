package api

// Older versions of files. The backup of the file share keeps one current copy
// of everything under <root>/webdav. When a changed file is about to overwrite
// that copy, rclone moves the old one to <root>/versions/<time of the run>/,
// where it stays for versionKeep. Restoring a version puts it beside the file,
// never over it.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"it-platform/backend/internal/syslog"
)

const (
	versionStamp = "20060102T150405Z"
	versionKeep  = 30 * 24 * time.Hour // as long as Trash keeps deleted files
)

var versionStampPattern = regexp.MustCompile(`^\d{8}T\d{6}Z$`)

// BackupVersion is one copy of a file held by the backup. Version is empty for
// the copy made by the latest backup.
type BackupVersion struct {
	Version string `json:"version"`
	Size    int64  `json:"size"`
	ModTime string `json:"mod_time"`
}

// backupFiles copies the file share to the backup, setting replaced copies
// aside, then drops the copies that are too old.
func (s *Server) backupFiles(ctx context.Context, volume, network string, env map[string]string, root string, now time.Time) error {
	aside := root + "/versions/" + now.UTC().Format(versionStamp)
	if _, err := s.Docker.RunRcloneCopy(ctx, volume, false, network, env, "/data", root+"/webdav", "--backup-dir", aside); err != nil {
		return err
	}
	stamps, err := s.versionStamps(ctx, network, env, root)
	if err != nil {
		return fmt.Errorf("list older versions: %w", err)
	}
	oldest := now.UTC().Add(-versionKeep).Format(versionStamp)
	for _, stamp := range stamps {
		if stamp < oldest {
			if _, err := s.Docker.Rclone(ctx, network, env, "purge", root+"/versions/"+stamp); err != nil {
				return fmt.Errorf("remove old versions: %w", err)
			}
		}
	}
	return nil
}

// versionStamps names the runs that set something aside.
func (s *Server) versionStamps(ctx context.Context, network string, env map[string]string, root string) ([]string, error) {
	// Look for the folder first: listing one that doesn't exist is an error on
	// an SFTP server.
	top, err := s.listBackup(ctx, network, env, root, "")
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(top, func(e BackupFileEntry) bool { return e.IsDir && e.Name == "versions" }) {
		return nil, nil
	}
	entries, err := s.listBackup(ctx, network, env, root, "versions")
	if err != nil {
		return nil, err
	}
	var stamps []string
	for _, e := range entries {
		if e.IsDir && versionStampPattern.MatchString(e.Name) {
			stamps = append(stamps, e.Name)
		}
	}
	return stamps, nil
}

var filterEscaper = strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`, `]`, `\]`, `{`, `\{`, `}`, `\}`)

// listVersions returns the backup's copies of one file: the current one first,
// then the older ones, newest first.
func (s *Server) listVersions(ctx context.Context, network string, env map[string]string, root, target string) ([]BackupVersion, error) {
	var found []BackupVersion
	current, err := s.listBackup(ctx, network, env, root+"/webdav", path.Dir(target))
	if err != nil {
		return nil, err
	}
	for _, e := range current {
		if !e.IsDir && e.Name == path.Base(target) {
			found = append(found, BackupVersion{Size: e.Size, ModTime: e.ModTime})
		}
	}

	stamps, err := s.versionStamps(ctx, network, env, root)
	if err != nil || len(stamps) == 0 {
		return found, err
	}
	raw, err := s.Docker.Rclone(ctx, network, env, "lsjson", "--no-mimetype", "--recursive", "--files-only",
		"--include", "/*/"+filterEscaper.Replace(target), root+"/versions")
	if err != nil {
		return nil, err
	}
	var listed []struct {
		Path    string
		Size    int64
		ModTime string
	}
	if err := json.Unmarshal([]byte(raw), &listed); err != nil {
		return nil, err
	}
	var older []BackupVersion
	for _, e := range listed {
		if stamp, rest, _ := strings.Cut(e.Path, "/"); rest == target && versionStampPattern.MatchString(stamp) {
			older = append(older, BackupVersion{Version: stamp, Size: e.Size, ModTime: e.ModTime})
		}
	}
	slices.SortFunc(older, func(a, b BackupVersion) int { return strings.Compare(b.Version, a.Version) })
	return append(found, older...), nil
}

// restoredName is where a version goes: beside the file, named after when that
// copy was saved, so restoring the same one twice adds nothing.
func restoredName(target string, saved time.Time) string {
	dir, base := path.Split(target)
	ext := path.Ext(base)
	if ext == base { // ".env" has a name, not an extension
		ext = ""
	}
	return dir + strings.TrimSuffix(base, ext) + " (saved " + saved.UTC().Format("2006-01-02 15-04-05") + " UTC)" + ext
}

// restoreVersion copies one of those copies into the file share and returns the
// path it was given.
func (s *Server) restoreVersion(ctx context.Context, volume, network string, env map[string]string, root, target, version string) (string, error) {
	// Only copy what a fresh listing shows, so nothing else can be named.
	versions, err := s.listVersions(ctx, network, env, root, target)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(versions, func(v BackupVersion) bool { return v.Version == version })
	if i < 0 {
		return "", errBackupEntryMissing
	}
	saved, err := time.Parse(time.RFC3339, versions[i].ModTime)
	if err != nil {
		return "", fmt.Errorf("saved time of %q: %w", target, err)
	}
	src := root + "/webdav/" + target
	if version != "" {
		src = root + "/versions/" + version + "/" + target
	}
	name := restoredName(target, saved)
	if err := s.Docker.RunRcloneCopyFile(ctx, volume, network, env, src, path.Join("/data", name)); err != nil {
		return "", err
	}
	return name, nil
}

type BackupVersionsOutput struct {
	Body struct {
		Versions []BackupVersion `json:"versions"`
	}
}

type RestoreVersionInput struct {
	SessionToken string `cookie:"itp_session"`
	Body         struct {
		Path    string `json:"path"`
		Version string `json:"version" required:"false" doc:"empty for the latest backup's copy"`
	}
}

type RestoreVersionOutput struct {
	Body struct {
		RestoredAs string `json:"restored_as"`
	}
}

func (s *Server) registerBackupVersions(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "list-backup-versions",
		Method:      "GET",
		Path:        "/api/backup/versions",
		Summary:     "List the copies of one file that the backup holds",
	}, func(ctx context.Context, in *BrowseBackupInput) (*BackupVersionsOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		target, err := cleanBackupPath(in.Path)
		if err != nil {
			return nil, err
		}
		if target == "" {
			return nil, huma.Error400BadRequest("pick a file")
		}
		env, root, err := s.rcloneRemote(ctx)
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		versions, err := s.listVersions(ctx, webdavBackupNetwork, env, root, target)
		if err != nil {
			return nil, internalError("Couldn’t read the backup. Check storage access and try again.", err)
		}
		out := &BackupVersionsOutput{}
		out.Body.Versions = append([]BackupVersion{}, versions...)
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "restore-backup-version",
		Method:      "POST",
		Path:        "/api/backup/restore-version",
		Summary:     "Restore one copy of a file beside the current one",
	}, func(ctx context.Context, in *RestoreVersionInput) (*RestoreVersionOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		target, err := cleanBackupPath(in.Body.Path)
		if err != nil {
			return nil, err
		}
		if target == "" {
			return nil, huma.Error400BadRequest("pick a file")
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
		env, root, err := s.rcloneRemote(ctx)
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		volume := s.Modules.VolumeName("fileshare-webdav", "webdav_data")
		name, err := s.restoreVersion(ctx, volume, webdavBackupNetwork, env, root, target, in.Body.Version)
		if errors.Is(err, errBackupEntryMissing) {
			return nil, huma.Error404NotFound("This item is no longer in the backup. Refresh the folder and try again.")
		}
		if err != nil {
			return nil, internalError("Couldn’t restore this item. Check storage access and try again.", err)
		}
		s.backfillWebdavFolders(ctx)
		syslog.Info("platform", "Restored a copy of %q from the backup as %q", target, name)
		out := &RestoreVersionOutput{}
		out.Body.RestoredAs = name
		return out, nil
	})
}
