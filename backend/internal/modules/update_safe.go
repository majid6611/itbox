package modules

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"golang.org/x/sys/unix"

	"it-platform/backend/internal/db"
)

// updateHealthTimeout is how long a freshly updated module gets to come up
// and stay up before the update is judged failed and rolled back.
const updateHealthTimeout = 90 * time.Second

func healthTimeout(manifest *Manifest) time.Duration {
	return max(updateHealthTimeout, time.Duration(manifest.StartSeconds)*time.Second)
}

// applyBundle puts a downloaded module version in place without risking
// what the module already holds:
//
//  1. safety copies first — a database snapshot (for modules that use the
//     shared database), a tar of each of the module's data volumes, and the
//     current module files — and no update if any of them fails;
//  2. unpack and restart on the new version;
//  3. wait for it to actually be healthy;
//  4. if it isn't, put the old files back and start the old version.
//
// The database is deliberately NOT restored on a rollback: that would
// erase whatever users saved since the update began. Migrations only add
// (see TestMigrationsDontDestroyData), so the old version runs fine on the
// newer schema. Restoring a snapshot stays a manual, explicit decision.
func (m *Manager) applyBundle(ctx context.Context, moduleID, version string, bundle []byte) error {
	if !filepath.IsLocal(moduleID) || moduleID == "." || filepath.Base(moduleID) != moduleID {
		return fmt.Errorf("invalid module ID %q", moduleID)
	}
	// Stage a complete replacement on the same filesystem. The outer
	// directory has no manifest, so catalog scans ignore it.
	work, err := os.MkdirTemp(m.registry.modulesDir, ".update-*")
	if err != nil {
		return fmt.Errorf("stage update: %w", err)
	}
	defer os.RemoveAll(work)
	candidate := filepath.Join(work, "candidate")
	if err := extractBundle(bundle, candidate); err != nil {
		return fmt.Errorf("extract module bundle: %w", err)
	}
	manifest, err := LoadManifest(candidate)
	if err != nil {
		return err
	}
	if manifest.ID != moduleID || manifest.Version != version || version == "" {
		return fmt.Errorf("expected %s version %s, got %s version %s", moduleID, version, manifest.ID, manifest.Version)
	}
	if manifest.Available {
		info, err := os.Stat(filepath.Join(candidate, manifest.ComposeFile))
		if !filepath.IsLocal(manifest.ComposeFile) || err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("invalid or missing compose file %q", manifest.ComposeFile)
		}
	}
	destDir := filepath.Join(m.registry.modulesDir, moduleID)
	old, hadOld := m.registry.Get(moduleID)
	status, installed, err := m.GetInstalled(ctx, moduleID)
	if err != nil {
		return fmt.Errorf("check install status: %w", err)
	}
	live := hadOld && installed && status.Status != "not_installed"

	if live {
		if !manifest.Available {
			return fmt.Errorf("installed module needs a compose file")
		}
		if old.NeedsDatabase || manifest.NeedsDatabase {
			if _, err := db.Snapshot(ctx, m.databaseURL, m.SnapshotDir, "before-update-"+moduleID); err != nil {
				return fmt.Errorf("not updating: couldn't take a safety snapshot of the database first: %w", err)
			}
		}
		if err := m.snapshotVolumes(ctx, moduleID); err != nil {
			return fmt.Errorf("not updating: couldn't save a copy of the module's data first: %w", err)
		}
		parent := filepath.Join(m.SnapshotDir, "module-files", moduleID)
		if err := os.MkdirAll(parent, 0700); err != nil {
			return err
		}
		keepDir, err := os.MkdirTemp(parent, old.Version+"-*")
		if err != nil {
			return err
		}
		if err := copyDir(destDir, keepDir); err != nil {
			return fmt.Errorf("not updating: couldn't keep a copy of the current version: %w", err)
		}
	}

	// Exchange directories atomically on the Linux Docker host. A failure
	// (including unsupported filesystems) leaves the current tree in place.
	if hadOld {
		err = unix.Renameat2(unix.AT_FDCWD, candidate, unix.AT_FDCWD, destDir, unix.RENAME_EXCHANGE)
	} else {
		err = os.Rename(candidate, destDir)
	}
	if err != nil {
		return fmt.Errorf("publish module: %w", err)
	}
	manifest.Dir = destDir
	m.registry.mu.Lock()
	m.registry.byID[moduleID] = manifest
	m.registry.mu.Unlock()
	if !live {
		return nil // a newly fetched module nobody has installed yet
	}

	start := status.Status != "stopped"
	err = m.doInstall(ctx, moduleID, manifest, status.Config, start)
	if err == nil && start {
		err = m.WaitHealthy(ctx, moduleID, healthTimeout(manifest))
	}
	if err == nil {
		return nil
	}

	// Failed: back to the version that was working.
	if rerr := unix.Renameat2(unix.AT_FDCWD, candidate, unix.AT_FDCWD, destDir, unix.RENAME_EXCHANGE); rerr != nil {
		m.markError(moduleID, rerr)
		return fmt.Errorf("update failed (%v); restoring previous module files failed: %w", err, rerr)
	}
	m.registry.mu.Lock()
	m.registry.byID[moduleID] = old
	m.registry.mu.Unlock()
	// The update deadline may have expired. Rollback needs its own budget.
	ctx, cancel := longOp()
	defer cancel()
	if rerr := m.doInstall(ctx, moduleID, old, status.Config, start); rerr != nil {
		m.markError(moduleID, rerr)
		return fmt.Errorf("update to %s failed (%v) and starting version %s again also failed: %w", manifest.Version, err, old.Version, rerr)
	}
	if start {
		if rerr := m.WaitHealthy(ctx, moduleID, healthTimeout(old)); rerr != nil {
			m.markError(moduleID, rerr)
			return fmt.Errorf("update to %s failed (%v); restored version %s but it isn't healthy either: %w", manifest.Version, err, old.Version, rerr)
		}
	}
	return fmt.Errorf("update to %s failed and was rolled back to %s: %w", manifest.Version, old.Version, err)
}

// snapshotVolumes saves a tar of each volume the module opted in to
// backing up, keeping the most recent few.
func (m *Manager) snapshotVolumes(ctx context.Context, moduleID string) error {
	vols := m.BackupVolumes(moduleID)
	if len(vols) == 0 {
		return nil
	}
	dir := filepath.Join(m.SnapshotDir, "volumes")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	stamp := time.Now().UTC().Format("20060102-150405.000000000")
	for key, volume := range vols {
		archive := filepath.Join(dir, fmt.Sprintf("%s-%s-%s.tar.gz", stamp, moduleID, key))
		engine, err := m.DockerFor(ctx, moduleID)
		if err != nil {
			return err
		}
		if err := engine.TarVolumeToFile(ctx, volume, archive); err != nil {
			return err
		}
		if err := db.VerifyArchive(archive); err != nil {
			os.Remove(archive)
			return fmt.Errorf("the copy of %s is damaged: %w", key, err)
		}
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.tar.gz"))
	sort.Strings(files)
	for len(files) > 10 {
		os.Remove(files[0])
		files = files[1:]
	}
	return nil
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		info, err := in.Stat()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, info.Mode().Perm())
		if err != nil {
			return err
		}
		defer out.Close()
		_, err = io.Copy(out, in)
		return err
	})
}
