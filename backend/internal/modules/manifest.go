package modules

import (
	"fmt"
	"it-platform/backend/internal/moduledb"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

type ConfigField struct {
	Key     string `yaml:"key" json:"key"`
	Label   string `yaml:"label" json:"label"`
	Type    string `yaml:"type" json:"type"`
	Default string `yaml:"default" json:"default"`
	// Hidden fields are never shown in the install form. Combined with
	// Type: "secret" and no default, the value is generated randomly at
	// install time instead of asked for (e.g. internal RPC/admin tokens).
	Hidden bool `yaml:"hidden,omitempty" json:"hidden,omitempty"`
}

type SoftDependency struct {
	ID          string `yaml:"id" json:"id"`
	Integration string `yaml:"integration" json:"integration"`
}

// Route describes a service/port of the module's own compose file to
// expose through the edge nginx. The primary route (Name == "") is
// published at <module id>.<base domain>; any additional named routes at
// <name>.<module id>.<base domain>. Modules with no web UI declare none.
type Route struct {
	Name    string `yaml:"name,omitempty" json:"name,omitempty"`
	Service string `yaml:"service" json:"service"`
	Port    int    `yaml:"port" json:"port"`
}

// PathRoute proxies one URL path prefix under the platform's own domain
// (e.g. "/api/portal/wiki") straight to a module's own service — distinct
// from Route above, which gets the module a whole subdomain of its own.
// For a feature-module like wiki, employees/admins need to keep hitting
// the same paths they always have on the main site, with the module's own
// container serving them behind the scenes rather than core.
type PathRoute struct {
	Path    string `yaml:"path" json:"path"`
	Service string `yaml:"service" json:"service"`
	Port    int    `yaml:"port" json:"port"`
	// StripPrefix removes Path before the request reaches the service.
	StripPrefix bool `yaml:"strip_prefix,omitempty" json:"strip_prefix,omitempty"`
}

type Manifest struct {
	ID               string           `yaml:"id" json:"id"`
	Name             string           `yaml:"name" json:"name"`
	Description      string           `yaml:"description" json:"description"`
	Category         string           `yaml:"category" json:"category"`
	Version          string           `yaml:"version" json:"version"`
	ComposeFile      string           `yaml:"compose_file" json:"-"`
	ConfigSchema     []ConfigField    `yaml:"config_schema" json:"config_schema"`
	SoftDependencies []SoftDependency `yaml:"soft_dependencies" json:"soft_dependencies"`
	Routes           []Route          `yaml:"routes" json:"routes,omitempty"`
	PathRoutes       []PathRoute      `yaml:"path_routes,omitempty" json:"path_routes,omitempty"`

	// Requires lists modules that must already be installed: this one is
	// useless without them (the office editor without a file share).
	Requires []string `yaml:"requires,omitempty" json:"requires,omitempty"`

	// Addons lists modules that change how this one is set up; see addons.go.
	Addons []string `yaml:"addons,omitempty" json:"-"`

	// StartSeconds is how long an update may wait for the module to become
	// healthy, for one that needs longer than the usual limit.
	StartSeconds int `yaml:"start_seconds,omitempty" json:"-"`

	BeforeStop *BeforeStop `yaml:"before_stop,omitempty" json:"-"`

	// NeedsDiskMB is roughly the disk the module's images and data take once
	// installed, for the free-space check before installing (default 1024).
	// Leave it out unless the images are unusually big.
	NeedsDiskMB int `yaml:"needs_disk_mb,omitempty" json:"-"`

	// NeedsMemoryMB is what the install check asks for, for a module whose
	// memory ceiling is set for its largest use rather than its usual one.
	// Leave it out to add up the compose file's mem_limit values.
	NeedsMemoryMB int `yaml:"needs_memory_mb,omitempty" json:"-"`

	// NeedsDatabase gets the module DATABASE_URL at install time (the
	// platform's own shared Postgres) — see Manager.databaseURL's doc
	// comment for why this exists at all despite modules normally being
	// data-isolated from core.
	NeedsDatabase bool `yaml:"needs_database,omitempty" json:"needs_database,omitempty"`

	// Database is what the module's own database login may touch; see
	// internal/moduledb.
	Database *moduledb.Access `yaml:"database,omitempty" json:"-"`

	// Remote modules may be installed on a second server. Only set it after
	// trying the module there for real.
	Remote bool `yaml:"remote,omitempty" json:"remote,omitempty"`

	// Hidden keeps a module that isn't ready to be offered out of the admin's
	// module lists. An installed one still shows, so it can be managed.
	Hidden bool `yaml:"hidden,omitempty" json:"-"`

	// NeedsTLS means this module's routes get served over a real HTTPS/WSS
	// listener (self-signed cert, generated and managed entirely by the
	// edge proxy — see proxy.Manager's ensureSelfSignedCert) instead of
	// the platform's usual plain-HTTP vhost. Exists because of video-jitsi:
	// its web frontend hardcodes wss:// for call signaling with no plain-
	// HTTP fallback at all, confirmed by reading the vendor image's own
	// config template — not a config option that platform-wide TLS
	// (whenever that lands) will make redundant for every module, but this
	// one specifically needs it now, self-signed cert warning and all.
	NeedsTLS bool `yaml:"needs_tls,omitempty" json:"needs_tls,omitempty"`

	// BackupVolumes lists this module's compose volume keys (as declared
	// under the compose file's top-level volumes:) that hold data worth
	// backing up beyond the shared Postgres — opt-in per module, so
	// volumes that are only caches or regenerated at start are skipped.
	BackupVolumes []string `yaml:"backup_volumes,omitempty" json:"-"`

	// ConnectNote is a short "how to use this" shown on the module's card
	// next to its address, for modules people connect to with another
	// program rather than just a web page (a file share, video calls).
	ConnectNote string `yaml:"connect_note,omitempty" json:"connect_note,omitempty"`

	// AddressKind says what kind of program connects to this module's
	// address, so the Module Store can show it the way that program wants
	// it ("webdav": dav:// in a Linux file browser, http:// elsewhere).
	AddressKind string `yaml:"address_kind,omitempty" json:"address_kind,omitempty"`

	// NeedsHostIP asks the platform to fill in HOST_IP: the server's own
	// address on its main network, for services that must tell clients
	// where to reach them (see video-jitsi).
	NeedsHostIP bool `yaml:"needs_host_ip,omitempty" json:"-"`

	// InternalPanel is a path in this platform's own frontend (e.g.
	// "/users") shown as a "Manage" link when the module is running —
	// for modules whose admin UI is a page we built ourselves rather
	// than the module's own web UI (which may not exist, or may be one
	// we've deliberately chosen not to expose).
	InternalPanel string `yaml:"internal_panel,omitempty" json:"internal_panel,omitempty"`

	// Available is true once the module has a compose file to install.
	// Modules without one are catalog stubs ("coming soon").
	Available bool `yaml:"-" json:"available"`

	// Dir is the absolute path to the module's catalog directory. Not part
	// of the YAML; set by the registry after loading.
	Dir string `yaml:"-" json:"-"`
}

func LoadManifest(dir string) (*Manifest, error) {
	path := filepath.Join(dir, "manifest.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read manifest %s: %w", path, err)
	}

	var m Manifest
	if err := yaml.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("parse manifest %s: %w", path, err)
	}
	if m.ID == "" {
		return nil, fmt.Errorf("manifest %s: id is required", path)
	}

	m.Available = m.ComposeFile != ""
	m.Dir = dir
	return &m, nil
}
