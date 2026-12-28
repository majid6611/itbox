package api

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/danielgtaylor/huma/v2"

	"it-platform/backend/internal/modules"
)

// sensitiveConfigKeyHints catches secret-looking config keys that aren't
// declared in a module's *current* manifest at all — e.g. leftovers from a
// since-removed field (vpn-netbird's old Dex integration left
// dex_client_secret/ldap_bind_password sitting in already-installed
// modules' stored config after Dex was dropped from the manifest; the
// schema-driven check below has nothing to match those against). A
// manifest can declare new sensitive fields it forgets to mark hidden, or
// a field can go stale like this — name-based matching is the backstop for
// both, on top of the precise, intentional manifest-driven redaction.
// database_url is here for the same reason management_pat is declared
// hidden in vpn-netbird's manifest: it's injected by doInstall for any
// module with needs_database: true (see modules/manifest.go), never
// something a module declares as a real ConfigSchema field, so the
// schema-driven check has nothing to match it against either — caught
// live during the wiki module's first install, where it briefly leaked
// the platform's own Postgres password over this endpoint.
var sensitiveConfigKeyHints = []string{"password", "secret", "token", "_key", "apikey", "database_url"}

func looksSensitive(key string) bool {
	lower := strings.ToLower(key)
	for _, hint := range sensitiveConfigKeyHints {
		if strings.Contains(lower, hint) {
			return true
		}
	}
	return false
}

// redactSecretConfig strips a module's hidden/secret config values before
// they leave the backend — GET /api/modules used to return every module's
// full config map verbatim, including fields the manifest itself marks
// `hidden: true` specifically so they're never shown to the admin (internal
// RPC secrets, API tokens, the NetBird management PAT, ...). The frontend
// never actually reads live secret values from this endpoint (the install
// form only uses config_schema defaults), so this can't regress anything —
// it just closes a needless exposure of every module's crown-jewel secrets
// in one authenticated API response.
func redactSecretConfig(manifest *modules.Manifest, config map[string]string) map[string]string {
	if config == nil {
		return nil
	}
	redact := make(map[string]bool, len(manifest.ConfigSchema))
	for _, f := range manifest.ConfigSchema {
		if f.Hidden || strings.HasPrefix(f.Type, "secret") {
			redact[f.Key] = true
		}
	}
	out := make(map[string]string, len(config))
	for k, v := range config {
		if redact[k] || looksSensitive(k) {
			continue
		}
		out[k] = v
	}
	return out
}

type ListModulesInput struct {
	SessionToken string `cookie:"itp_session"`
}

type ModuleLink struct {
	Name     string `json:"name"`
	Hostname string `json:"hostname"`
}

type ListModulesOutput struct {
	Body struct {
		Catalog  []*modules.Manifest           `json:"catalog"`
		Statuses []modules.Status              `json:"statuses"`
		Links    map[string][]ModuleLink       `json:"links"`
		Updates  map[string]modules.UpdateInfo `json:"updates"`
		// Fit says, per module, whether this server has room for it now.
		Fit map[string]modules.Fit `json:"fit"`
	}
}

type CheckUpdatesInput struct {
	SessionToken string `cookie:"itp_session"`
}

type CheckUpdatesOutput struct {
	Body struct {
		Updates []modules.UpdateInfo `json:"updates"`
	}
}

type ModuleIDInput struct {
	SessionToken string `cookie:"itp_session"`
	ID           string `path:"id"`
}

type InstallModuleInput struct {
	SessionToken string `cookie:"itp_session"`
	ID           string `path:"id"`
	// Server is the second server to install on; 0 is this one.
	Server int `query:"server"`
	Body   map[string]string
}

type SetVisibilityInput struct {
	SessionToken string `cookie:"itp_session"`
	ID           string `path:"id"`
	Body         struct {
		Visibility string `json:"visibility"` // "public" or "private"
	}
}

type ModuleActionOutput struct {
	Body struct {
		Success bool `json:"success"`
	}
}

// moduleError passes on a refusal in its own words.
func moduleError(msg string, err error) huma.StatusError {
	var refusal modules.UserError
	if errors.As(err, &refusal) {
		return huma.Error400BadRequest(refusal.Error())
	}
	return huma.Error400BadRequest(msg, err)
}

// offered leaves out hidden modules that aren't installed.
func offered(catalog []*modules.Manifest, statuses []modules.Status) ([]*modules.Manifest, []modules.Status) {
	installed := map[string]bool{}
	for _, st := range statuses {
		installed[st.ModuleID] = st.Status != "not_installed"
	}
	hidden := map[string]bool{}
	shown := []*modules.Manifest{}
	for _, m := range catalog {
		if m.Hidden && !installed[m.ID] {
			hidden[m.ID] = true
			continue
		}
		shown = append(shown, m)
	}
	kept := []modules.Status{}
	for _, st := range statuses {
		if !hidden[st.ModuleID] {
			kept = append(kept, st)
		}
	}
	return shown, kept
}

func registerModules(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "list-modules",
		Method:      "GET",
		Path:        "/api/modules",
		Summary:     "List the module catalog with install status",
	}, func(ctx context.Context, in *ListModulesInput) (*ListModulesOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		statuses, err := s.Modules.ListStatuses(ctx)
		if err != nil {
			return nil, internalError("list statuses", err)
		}
		for i, st := range statuses {
			if manifest, ok := s.Registry.Get(st.ModuleID); ok {
				statuses[i].Config = redactSecretConfig(manifest, st.Config)
			}
		}
		s.showRealState(ctx, statuses)

		out := &ListModulesOutput{}
		out.Body.Catalog, out.Body.Statuses = offered(s.Registry.List(), statuses)
		out.Body.Updates = s.Modules.UpdatesSnapshot()
		out.Body.Links = make(map[string][]ModuleLink)
		out.Body.Fit = make(map[string]modules.Fit)
		for _, man := range out.Body.Catalog {
			if man.Available {
				out.Body.Fit[man.ID] = modules.CheckFit(man)
			}
		}
		for _, man := range out.Body.Catalog {
			for _, r := range man.Routes {
				out.Body.Links[man.ID] = append(out.Body.Links[man.ID], ModuleLink{
					Name:     r.Name,
					Hostname: s.Modules.Hostname(man.ID, r.Name),
				})
			}
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "install-module",
		Method:      "POST",
		Path:        "/api/modules/{id}/install",
		Summary:     "Start installing a module in the background; poll GET /api/modules for status",
	}, func(ctx context.Context, in *InstallModuleInput) (*ModuleActionOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		if err := s.Modules.InstallOn(ctx, in.ID, in.Body, in.Server); err != nil {
			return nil, moduleError("install failed", err)
		}
		if in.ID == "vpn-netbird" {
			// Runs independently of the install goroutine above: waits for
			// the module to actually come up, then does the one-time
			// dance only NetBird's own API can do (not config.yaml) —
			// bootstrap the first account and get a management token our
			// own panel uses for everything else (setup keys, peer list,
			// routes).
			go func() {
				bgCtx := s.workerContext()
				s.bootstrapNetbird(bgCtx)
				// Depends on bootstrapNetbird's management token, so it
				// can't run concurrently with it — chained, not a
				// separate goroutine.
				s.bootstrapInternalGateway(bgCtx)
			}()
		}
		if in.ID == "compute-mesh" {
			// Same shape as vpn-netbird's bootstrap below: wait for the
			// module to actually come up, then do the one-time setup
			// (create the device group) that has no config-time
			// equivalent — see bootstrapComputeMesh's own doc comment.
			go s.bootstrapComputeMesh(s.workerContext())
		}
		if in.ID == "calendar-radicale" {
			// Same shape again: wait for the module to come up, then seed
			// Radicale's two internal accounts and the shared company
			// calendar — see bootstrapCalendar's own doc comment.
			go s.bootstrapCalendar(s.workerContext())
		}
		if in.ID == "contacts-radicale" {
			// Same as the calendar: seed Radicale's internal accounts and
			// the shared company address book once it is up.
			go s.bootstrapContacts(s.workerContext())
		}
		if in.ID == "fileshare-webdav" {
			// Every other user/group management endpoint creates a WebDAV
			// folder at the moment it creates the LDAP account/group — but
			// that only covers accounts created *after* WebDAV exists. If
			// LDAP was set up first (the normal order — see
			// ldap-openldap's hard dependency on vpn-netbird above, WebDAV
			// has no such ordering requirement), every existing user and
			// group would otherwise have working logins but no folder to
			// actually use, and no way to create one themselves (root is
			// read-only by design). Back-fill everyone already in the
			// directory once the module is actually up.
			go s.backfillWebdavFolders(s.workerContext())
		}
		out := &ModuleActionOutput{}
		out.Body.Success = true
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "enable-module",
		Method:      "POST",
		Path:        "/api/modules/{id}/enable",
		Summary:     "Start a stopped module",
	}, func(ctx context.Context, in *ModuleIDInput) (*ModuleActionOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		if err := s.Modules.Enable(ctx, in.ID); err != nil {
			return nil, moduleError("enable failed", err)
		}
		out := &ModuleActionOutput{}
		out.Body.Success = true
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "disable-module",
		Method:      "POST",
		Path:        "/api/modules/{id}/disable",
		Summary:     "Stop a running module",
	}, func(ctx context.Context, in *ModuleIDInput) (*ModuleActionOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		if err := s.Modules.Disable(ctx, in.ID); err != nil {
			return nil, moduleError("disable failed", err)
		}
		out := &ModuleActionOutput{}
		out.Body.Success = true
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "set-module-visibility",
		Method:      "POST",
		Path:        "/api/modules/{id}/visibility",
		Summary:     "Make a module's primary route public (reachable on the internet) or private (VPN-only)",
	}, func(ctx context.Context, in *SetVisibilityInput) (*ModuleActionOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		if err := s.Modules.SetVisibility(ctx, in.ID, in.Body.Visibility); err != nil {
			return nil, huma.Error400BadRequest("set visibility failed", err)
		}
		out := &ModuleActionOutput{}
		out.Body.Success = true
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "uninstall-module",
		Method:      "DELETE",
		Path:        "/api/modules/{id}",
		Summary:     "Stop and remove a module",
	}, func(ctx context.Context, in *ModuleIDInput) (*ModuleActionOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		if err := s.Modules.Uninstall(ctx, in.ID); err != nil {
			return nil, huma.Error400BadRequest("uninstall failed", err)
		}
		out := &ModuleActionOutput{}
		out.Body.Success = true
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "check-module-updates",
		Method:      "POST",
		Path:        "/api/modules/check-updates",
		Summary:     "Check the module registry for new or updated modules",
	}, func(ctx context.Context, in *CheckUpdatesInput) (*CheckUpdatesOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		updates, err := s.Modules.CheckForUpdates(ctx)
		if err != nil {
			return nil, huma.Error502BadGateway("could not reach the module registry", err)
		}
		out := &CheckUpdatesOutput{}
		out.Body.Updates = updates
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "update-module",
		Method:      "POST",
		Path:        "/api/modules/{id}/update",
		Summary:     "Download and apply the latest version of a module found by the last update check",
	}, func(ctx context.Context, in *ModuleIDInput) (*ModuleActionOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		// Returns as soon as the update has started; its progress and result
		// show up on the module's update entry in GET /api/modules.
		if err := s.Modules.ApplyUpdate(ctx, in.ID); err != nil {
			return nil, huma.Error400BadRequest("update failed", err)
		}
		out := &ModuleActionOutput{}
		out.Body.Success = true
		return out, nil
	})
}

// showRealState makes what the Module Store shows match what Docker is doing.
// The saved status means "this module should be running" (set when it was
// installed or enabled, and relied on by health checks and other modules), so
// it stays "running" after a reboot or a crash. For display only, a module
// that should be running but whose containers aren't is reported as
// "stopped" — the Store then offers Enable, which starts it again. If Docker
// can't be asked, the saved status is left alone.
func (s *Server) showRealState(ctx context.Context, statuses []modules.Status) {
	var wg sync.WaitGroup
	for i := range statuses {
		if statuses[i].Status != "running" {
			continue
		}
		wg.Add(1)
		go func(st *modules.Status) {
			defer wg.Done()
			if ok, detail, err := s.Modules.Health(ctx, st.ModuleID); err == nil && !ok {
				st.Status = "stopped"
				st.ServerOffline = st.Server != "" && strings.HasPrefix(detail, modules.CantReach)
			}
		}(&statuses[i])
	}
	wg.Wait()
}
