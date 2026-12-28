package modules

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"it-platform/backend/internal/docker"
	"it-platform/backend/internal/link"
	"it-platform/backend/internal/servers"
)

// A module runs on this server unless servers says otherwise.
func (m *Manager) placement(ctx context.Context, moduleID string) (servers.Server, bool, error) {
	if m.Servers == nil {
		return servers.Server{}, false, nil
	}
	return m.Servers.Of(ctx, moduleID)
}

func (m *Manager) dockerOn(w servers.Server) *docker.Client {
	return m.docker.On("ssh://root@" + w.LinkIP())
}

// DockerFor returns the Docker that runs a module: this server's, or that of
// the server it is placed on.
func (m *Manager) DockerFor(ctx context.Context, moduleID string) (*docker.Client, error) {
	w, remote, err := m.placement(ctx, moduleID)
	if err != nil {
		return nil, fmt.Errorf("find the module's server: %w", err)
	}
	if !remote {
		return m.docker, nil
	}
	return m.dockerOn(w), nil
}

// reachable says whether another server's Docker answers.
func (m *Manager) reachable(ctx context.Context, w servers.Server) bool {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return m.dockerOn(w).Ping(ctx) == nil
}

// targetServer decides where an install goes: an installed module stays where
// it is (a retry, an update); a new one goes where it was asked to.
func (m *Manager) targetServer(ctx context.Context, manifest *Manifest, installed bool, serverID int) (int, error) {
	current, remote, err := m.placement(ctx, manifest.ID)
	if err != nil {
		return 0, err
	}
	if installed {
		if serverID != 0 && (!remote || current.ID != serverID) {
			return 0, UserError("Uninstall it first to move it to another server.")
		}
		if !remote {
			return 0, nil
		}
		return current.ID, nil
	}
	if serverID == 0 {
		return 0, nil
	}
	if !manifest.Remote || m.Servers == nil {
		return 0, UserError(manifest.Name + " can only run on the main server.")
	}
	w, err := m.Servers.Get(ctx, serverID)
	if err != nil {
		return 0, err
	}
	if !w.Joined {
		return 0, UserError(w.Name + " hasn't been connected yet: run its join command first.")
	}
	if !m.reachable(ctx, w) {
		return 0, UserError(CantReach + w.Name + ". Check that it is switched on and on the office network.")
	}
	return w.ID, nil
}

// remoteDatabaseURL points a module on another server at the database gate.
func remoteDatabaseURL(databaseURL string) (string, error) {
	u, err := url.Parse(databaseURL)
	if err != nil {
		return "", err
	}
	u.Host = net.JoinHostPort(link.MainIP, strconv.Itoa(link.DBPort))
	q := u.Query()
	q.Set("sslmode", "disable") // the link itself is encrypted
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// publishOnLink opens the ports the main server's web proxy needs, on the
// encrypted link only.
func publishOnLink(manifest *Manifest, ip string) string {
	ports := map[string][]int{}
	for _, r := range manifest.PathRoutes {
		if !slices.Contains(ports[r.Service], r.Port) {
			ports[r.Service] = append(ports[r.Service], r.Port)
		}
	}
	var names []string
	for name := range ports {
		names = append(names, name)
	}
	if len(names) == 0 {
		return ""
	}
	slices.Sort(names)
	var b strings.Builder
	b.WriteString("services:\n")
	for _, name := range names {
		fmt.Fprintf(&b, "  %s:\n    ports:\n", name)
		for _, p := range ports[name] {
			fmt.Fprintf(&b, "      - \"%s:%d:%d\"\n", ip, p, p)
		}
	}
	return b.String()
}

// UserError is a refusal worded for the person who asked.
type UserError string

func (e UserError) Error() string { return string(e) }

// CantReach begins Health's detail when the module's server doesn't answer.
const CantReach = "Can't reach "

// mustReach refuses, before anything is changed, to act on a module whose
// server doesn't answer: docker would hang, with the module half taken down.
func (m *Manager) mustReach(ctx context.Context, moduleID string) error {
	w, remote, err := m.placement(ctx, moduleID)
	if err != nil || !remote || m.reachable(ctx, w) {
		return err
	}
	return UserError(CantReach + w.Name + ". Check that it is switched on and on the office network.")
}
