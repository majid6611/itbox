package modules

// Add-ons: a module may list others that change how it is set up (video calls
// gain the transcription button when meeting transcripts are installed). The
// host's compose file reads ADDON_<ID> ("1" or "0"), and the host is rendered
// again whenever one of them comes or goes.

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"it-platform/backend/internal/syslog"
)

func addonEnv(addons []string, running func(string) bool) map[string]string {
	env := make(map[string]string, len(addons))
	for _, id := range addons {
		v := "0"
		if running(id) {
			v = "1"
		}
		env["ADDON_"+strings.ToUpper(strings.ReplaceAll(id, "-", "_"))] = v
	}
	return env
}

// blockingAddon names the first of addons that is still installed, or "".
func blockingAddon(addons []string, installed func(string) bool) string {
	if i := slices.IndexFunc(addons, installed); i >= 0 {
		return addons[i]
	}
	return ""
}

func (m *Manager) moduleRunning(ctx context.Context, id string) bool {
	st, ok, err := m.GetInstalled(ctx, id)
	return err == nil && ok && st.Status == "running"
}

// checkNoAddons refuses to stop or remove a module an add-on is attached to.
func (m *Manager) checkNoAddons(ctx context.Context, moduleID string) error {
	manifest, ok := m.registry.Get(moduleID)
	if !ok {
		return nil
	}
	id := blockingAddon(manifest.Addons, func(id string) bool {
		_, ok, err := m.GetInstalled(ctx, id)
		return err == nil && ok
	})
	if id == "" {
		return nil
	}
	name := id
	if other, ok := m.registry.Get(id); ok {
		name = other.Name
	}
	return fmt.Errorf("Remove %s first.", name)
}

// refreshHosts renders and restarts every running module that lists addonID.
func (m *Manager) refreshHosts(addonID string) {
	ctx, cancel := longOp()
	defer cancel()
	for _, host := range m.registry.List() {
		if !slices.Contains(host.Addons, addonID) || !m.moduleRunning(ctx, host.ID) {
			continue
		}
		if err := m.refresh(ctx, host); err != nil {
			syslog.Error(host.ID, "Couldn't apply the change for %s: %v. Install the module again to retry.", addonID, err)
		}
	}
}

func (m *Manager) refresh(ctx context.Context, manifest *Manifest) error {
	done, err := m.beginOp(manifest.ID)
	if err != nil {
		return err
	}
	defer done()
	var raw []byte
	if err := m.db.QueryRow(ctx, `SELECT config FROM installed_modules WHERE module_id = $1`, manifest.ID).Scan(&raw); err != nil {
		return err
	}
	config := map[string]string{}
	if err := json.Unmarshal(raw, &config); err != nil {
		return err
	}
	return m.doInstall(ctx, manifest.ID, manifest, config, true)
}

// requiredFirst orders ids so that each follows the installed modules it
// requires, keeping the given order otherwise.
func requiredFirst(ids []string, requires func(string) []string) []string {
	out := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	var add func(string)
	add = func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		for _, r := range requires(id) {
			if slices.Contains(ids, r) {
				add(r)
			}
		}
		out = append(out, id)
	}
	for _, id := range ids {
		add(id)
	}
	return out
}
