package modules

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"it-platform/backend/internal/syslog"
	"it-platform/backend/internal/zone"
)

// zoneKey is the variable module compose files take a chosen zone from; left
// unset, they follow the machine's /etc/localtime.
const zoneKey = "ITBOX_TZ"

func (m *Manager) initTimeZone(ctx context.Context) error {
	var name string
	err := m.db.QueryRow(ctx, `SELECT time_zone FROM platform_settings WHERE id = true`).Scan(&name)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("load time zone: %w", err)
	}
	if err := zone.Set(name); err != nil {
		// A zone this machine no longer knows must not stop the platform.
		syslog.Warn("platform", "Using the server's time zone: %v", err)
		return nil
	}
	m.timeZone.Store(&name)
	return nil
}

// TimeZone is the zone chosen in Settings, "" for the machine's own.
func (m *Manager) TimeZone() string {
	if name := m.timeZone.Load(); name != nil {
		return *name
	}
	return ""
}

// SetTimeZone saves the choice and restarts, in the background, the modules
// that show or record clock times.
func (m *Manager) SetTimeZone(ctx context.Context, name string) error {
	if err := zone.Set(name); err != nil {
		return err
	}
	if _, err := m.db.Exec(ctx, `UPDATE platform_settings SET time_zone = $1 WHERE id = true`, name); err != nil {
		zone.Set(m.TimeZone())
		return fmt.Errorf("save time zone: %w", err)
	}
	m.timeZone.Store(&name)
	go m.applyTimeZone()
	return nil
}

// applyTimeZone gives every installed module the current choice. A stopped
// one only has its settings rewritten, for when it is switched on again.
func (m *Manager) applyTimeZone() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	statuses, err := m.ListStatuses(ctx)
	if err != nil {
		syslog.Error("platform", "Couldn't apply the time zone to modules: %v", err)
		return
	}
	for _, st := range statuses {
		if err := m.applyTimeZoneTo(ctx, st.ModuleID); err != nil {
			syslog.Error("platform", "Couldn't apply the time zone to %s: %v. Restart it from the Module Store.", st.ModuleID, err)
		}
	}
}

func (m *Manager) applyTimeZoneTo(ctx context.Context, id string) error {
	dir := m.projectDir(id)
	compose, err := os.ReadFile(filepath.Join(dir, "docker-compose.yaml"))
	if errors.Is(err, os.ErrNotExist) || err == nil && !strings.Contains(string(compose), zoneKey) {
		return nil // nothing in it shows the time
	}
	if err != nil {
		return err
	}
	done, err := m.beginOp(id)
	if err != nil {
		return err
	}
	defer done()
	if err := setEnvLine(filepath.Join(dir, ".env"), zoneKey, m.TimeZone()); err != nil {
		return err
	}
	st, ok, err := m.GetInstalled(ctx, id)
	if err != nil || !ok || st.Status != "running" {
		return err
	}
	engine, err := m.DockerFor(ctx, id)
	if err != nil {
		return err
	}
	return engine.ComposeUp(ctx, dir, m.projectName(id))
}

// setEnvLine sets one KEY=VALUE line of a module's .env file, or removes it
// when the value is empty. The file is replaced whole, never half written.
func setEnvLine(path, key, value string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var lines []string
	for _, line := range strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n") {
		if !strings.HasPrefix(line, key+"=") {
			lines = append(lines, line)
		}
	}
	if value != "" {
		lines = append(lines, key+"="+value)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
