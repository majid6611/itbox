// Package docker orchestrates module containers by shelling out to the
// `docker compose` CLI against the host's Docker socket, rather than
// reimplementing compose-file semantics against the low-level Engine API.
// The backend container must have the docker CLI installed and
// /var/run/docker.sock bind-mounted for this to work (docker-outside-of-docker).
package docker

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// safeEnv returns a minimal environment for docker/docker-compose
// subprocesses — just enough for the CLI to run (PATH, HOME, and
// DOCKER_HOST/DOCKER_CONFIG if set) — deliberately NOT the backend's own
// full process environment. Without this, our own env vars (BASE_DOMAIN,
// DATABASE_URL, ADMIN_PASSWORD, ...) leak into every subprocess call; for
// `docker compose` specifically this is worse than just a leak — Compose's
// ${VAR} interpolation prioritizes an inherited shell env var over a
// project's own .env file, so an updated Settings value (or any module
// config field whose name happens to collide with one of ours) would
// silently keep resolving to whatever this container's env said at
// startup, no matter what gets freshly written to the module's .env.
func safeEnv() []string {
	var env []string
	for _, key := range []string{"PATH", "HOME", "DOCKER_HOST", "DOCKER_CONFIG"} {
		if v, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+v)
		}
	}
	return env
}

// Client runs docker on this server, or, with Host set, on another one.
type Client struct{ Host string }

func NewClient() *Client {
	return &Client{}
}

// On returns a client for the Docker on another server, e.g. ssh://root@10.0.0.2.
func (c *Client) On(host string) *Client { return &Client{Host: host} }

func (c *Client) env() []string {
	env := safeEnv()
	if c.Host != "" {
		env = append(env, "DOCKER_HOST="+c.Host) // the last value wins
	}
	return env
}

// Ping verifies the docker CLI can reach the daemon.
func (c *Client) Ping(ctx context.Context) error {
	return c.run(ctx, "", "info", "--format", "{{.ServerVersion}}")
}

// ComposeUp brings a module's stack up in detached mode.
func (c *Client) ComposeUp(ctx context.Context, dir, project string) error {
	return c.run(ctx, dir, "compose", "-p", project, "up", "-d")
}

// ComposeDown stops and removes a module's stack's containers and network.
// Named volumes are preserved (module data is not deleted on disable/uninstall).
func (c *Client) ComposeDown(ctx context.Context, dir, project string) error {
	return c.run(ctx, dir, "compose", "-p", project, "down")
}

// ComposeStatus returns "running", "stopped", or "unknown" for a module's stack.
func (c *Client) ComposeStatus(ctx context.Context, dir, project string) (string, error) {
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", "compose", "-p", project, "ps", "--status", "running", "-q")
	cmd.Dir = dir
	cmd.Env = c.env()
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "unknown", fmt.Errorf("compose ps: %w", err)
	}
	if out.Len() > 0 {
		return "running", nil
	}
	return "stopped", nil
}

// ReloadNginx tells the edge nginx container to reload its config
// (picking up vhosts the proxy manager just wrote/removed) without
// dropping existing connections.
func (c *Client) ReloadNginx(ctx context.Context, containerName string) error {
	return c.run(ctx, "", "exec", containerName, "nginx", "-s", "reload")
}

// ReadVolumeFile reads a file out of a named Docker volume via a
// throwaway busybox container — for reading a module's own config file
// when we need to modify it out-of-band (e.g. syncing an LDAP user's
// login into WebDAV's config, which has no live API to do that).
func (c *Client) ReadVolumeFile(ctx context.Context, volume, path string) (string, error) {
	var out bytes.Buffer
	var stderr diagnosticTail
	cmd := exec.CommandContext(ctx, "docker", "run", "--rm", "-v", volume+":/target:ro", "busybox", "cat", "/target/"+path)
	cmd.Env = c.env()
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("read %s from volume %s: %w: %s", path, volume, err, stderr.String())
	}
	return out.String(), nil
}

// WriteVolumeFile overwrites a file in a named Docker volume via a
// throwaway busybox container.
func (c *Client) WriteVolumeFile(ctx context.Context, volume, path, content string) error {
	var stderr diagnosticTail
	cmd := exec.CommandContext(ctx, "docker", "run", "--rm", "-i", "-v", volume+":/target", "busybox", "sh", "-c", "cat > /target/"+path)
	cmd.Env = c.env()
	cmd.Stdin = strings.NewReader(content)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("write %s to volume %s: %w: %s", path, volume, err, stderr.String())
	}
	return nil
}

// HostRoutes returns the host's own IPv4 routing table (`ip -4 route`),
// read from a throwaway busybox container on the host's network — this
// backend runs on a Docker bridge, so its own routing table says nothing
// about the office LAN the host is actually plugged into.
func (c *Client) HostRoutes(ctx context.Context) (string, error) {
	var out, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", "run", "--rm", "--network", "host", "busybox", "ip", "-4", "route")
	cmd.Env = c.env()
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("read host routes: %w: %s", err, stderr.String())
	}
	return out.String(), nil
}

// HostPrimaryIP returns the address this server uses on its main network —
// the one office computers reach it at — read from the host's own routing
// table. Services that hand their address to clients (a video bridge
// telling browsers where to send media) can't see it from inside a
// container, where they only know Docker's internal one.
func (c *Client) HostPrimaryIP(ctx context.Context) (string, error) {
	run := func(args ...string) string {
		cmd := exec.CommandContext(ctx, "docker", append([]string{"run", "--rm", "--network", "host", "busybox", "ip", "-4", "route"}, args...)...)
		cmd.Env = c.env()
		out, _ := cmd.Output()
		return string(out)
	}
	for _, text := range []string{run("get", "1.1.1.1"), run()} {
		fields := strings.Fields(text)
		for i, f := range fields {
			if f == "src" && i+1 < len(fields) {
				return fields[i+1], nil
			}
		}
	}
	return "", fmt.Errorf("couldn't read this server's address from its routes")
}

// RestartContainer restarts a running container by name — e.g. to pick up
// a config file that was just rewritten out-of-band.
func (c *Client) RestartContainer(ctx context.Context, containerName string) error {
	return c.run(ctx, "", "restart", containerName)
}

// RunRcloneCopy runs `rclone copy` (never `sync`) in a throwaway
// container, mounting volume at /data — deliberately `copy`, not `sync`:
// sync mirrors deletions, so a file someone deleted from WebDAV would be
// deleted from the backup on the very next run too, defeating the most
// common reason to want a backup at all (recovering something that was
// accidentally deleted, not just full data loss). Works for both
// directions: backup mounts read-only and copies /data -> a bucket path;
// restore mounts read-write and copies a bucket path -> /data. env
// drives rclone's remote config (no config file needed) — identical
// either way for our own Garage bucket or a real AWS one. network lets
// it resolve internal container addresses like Garage's, needed for a
// local destination but harmless for a real AWS one too.
func (c *Client) RunRcloneCopy(ctx context.Context, volume string, volumeWritable bool, network string, env map[string]string, src, dst string, extra ...string) (string, error) {
	return c.runRcloneOnVolume(ctx, "copy", volume, volumeWritable, network, env, src, dst, extra...)
}

// RunRcloneCopyFile copies one file from the remote into the volume under
// another name. A file that is already there under that name is left alone.
func (c *Client) RunRcloneCopyFile(ctx context.Context, volume, network string, env map[string]string, src, dst string) error {
	_, err := c.runRcloneOnVolume(ctx, "copyto", volume, true, network, env, src, dst, "--ignore-existing")
	return err
}

func (c *Client) runRcloneOnVolume(ctx context.Context, verb, volume string, volumeWritable bool, network string, env map[string]string, src, dst string, extra ...string) (string, error) {
	mode := ":ro"
	if volumeWritable {
		mode = ""
	}
	args := []string{"run", "--rm", "-v", volume + ":/data" + mode, "--network", network}
	for k, v := range env {
		args = append(args, "-e", k+"="+v)
	}
	args = append(args, "rclone/rclone:latest", verb, src, dst, "--log-level", "ERROR")
	args = append(args, extra...)

	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Env = c.env()
	var output diagnosticTail
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Run(); err != nil {
		return output.String(), fmt.Errorf("rclone %s: %w: %s", verb, err, output.String())
	}
	return output.String(), nil
}

// Exec runs a command inside a running container and returns its combined
// output — for one-off commands like the internal gateway's `netbird up`,
// where there's no other API to drive it.
func (c *Client) Exec(ctx context.Context, containerName string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", append([]string{"exec", containerName}, args...)...)
	cmd.Env = c.env()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("docker exec %s %v: %w: %s", containerName, args, err, string(out))
	}
	return string(out), nil
}

func (c *Client) run(ctx context.Context, dir string, args ...string) error {
	cmd := exec.CommandContext(ctx, "docker", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = c.env()
	var stderr diagnosticTail
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("docker %v: %w: %s", args, err, stderr.String())
	}
	return nil
}

// Tables a restore must never touch: the history and
// settings of the very backup system being used to restore, and the audit
// log (a restore must never rewind the record of who did what).
var backupKeepTables = []string{"backup_runs", "backup_runs_id_seq", "backup_config", "audit_log", "audit_log_id_seq"}

func databaseDumpScript() string {
	script := `exec pg_dump -Fc --no-owner --no-privileges --exclude-table-data=public.sessions --exclude-table-data=public.employee_sessions`
	// A copy of mail the provider holds: left out, so no backup carries
	// anyone's mail. The Email module fills it again.
	script += ` --exclude-table-data=public.mail_folders --exclude-table-data=public.mail_messages`
	for _, t := range backupKeepTables {
		script += " --exclude-table=" + t
	}
	return script + ` "$DBURL"`
}

// DumpDatabaseToRemote streams a pg_dump of the platform database straight
// into a remote file (rclone rcat) — nothing is staged on disk. The
// excluded tables are left out entirely, so a restore (which drops and
// recreates what the dump contains) can't touch them: the backup panel's
// own history and destination settings are what the operator just used to
// start the restore, and must survive it.
func (c *Client) DumpDatabaseToRemote(ctx context.Context, network, databaseURL string, env map[string]string, dst string) error {
	dump := []string{"run", "--rm", "--network", network, "-e", "DBURL=" + databaseURL, "postgres:16-alpine", "sh", "-c"}
	dump = append(dump, databaseDumpScript())
	// Written under a temporary name and moved into place only once the whole
	// dump has gone through: if pg_dump dies half-way, rclone still sees the
	// stream end and would store the cut-off file over the last good backup.
	if err := c.pipe(ctx, dump, rcloneArgs(network, env, "rcat", dst+".new")); err != nil {
		return err
	}
	if _, err := c.Rclone(ctx, network, env, "moveto", dst+".new", dst); err != nil {
		return err
	}
	return nil
}

// Rclone runs one rclone subcommand against the remote configured by env and
// returns what it printed (stdout only, so `lsjson` output stays parseable).
func (c *Client) Rclone(ctx context.Context, network string, env map[string]string, args ...string) (string, error) {
	run := []string{"run", "--rm", "--network", network}
	for k, v := range env {
		run = append(run, "-e", k+"="+v)
	}
	run = append(run, "rclone/rclone:latest")
	run = append(run, args...)
	cmd := exec.CommandContext(ctx, "docker", run...)
	cmd.Env = c.env()
	var stdout rcloneOutput
	var stderr diagnosticTail
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("rclone %s: %w: %s", args[0], err, stderr.String())
	}
	if stdout.overflow {
		return "", ErrRcloneOutputLimit
	}
	return string(stdout.data), nil
}

// pg_dump --exclude-table skips the audit trigger but still exports its
// function. Dropping that function would break the live trigger, so omit it
// from the restore list, including for archives made before this fix.
// The disposable container needs scratch space for one compressed dump.
const databaseRestoreScript = `
set -eu
umask 077
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
cat > "$dir/db.dump"
pg_restore --list "$dir/db.dump" > "$dir/all"
# Old archives can contain valid tokens. Restore table definitions only.
sed -e '/^[0-9][0-9]*; [0-9][0-9]* [0-9][0-9]* FUNCTION public audit_log_guard() /d' \
    -e '/^[0-9][0-9]*; [0-9][0-9]* [0-9][0-9]* TABLE DATA public sessions /d' \
    -e '/^[0-9][0-9]*; [0-9][0-9]* [0-9][0-9]* TABLE DATA public employee_sessions /d' "$dir/all" > "$dir/restore"
pg_restore --clean --if-exists --no-owner --single-transaction --use-list="$dir/restore" -d "$DBURL" "$dir/db.dump"
`

// RestoreDatabaseFromRemote replaces platform data in one transaction.
func (c *Client) RestoreDatabaseFromRemote(ctx context.Context, network, databaseURL string, env map[string]string, src string) error {
	restore := []string{"run", "--rm", "-i", "--network", network, "-e", "DBURL=" + databaseURL, "postgres:16-alpine",
		"sh", "-c", databaseRestoreScript}
	return c.pipe(ctx, rcloneArgs(network, env, "cat", src), restore)
}

// rcloneArgs builds a `docker run` for a one-shot rclone subcommand that
// reads or writes stdin/stdout (-i keeps stdin attached for rcat).
func rcloneArgs(network string, env map[string]string, sub, path string) []string {
	args := []string{"run", "--rm", "-i", "--network", network}
	for k, v := range env {
		args = append(args, "-e", k+"="+v)
	}
	return append(args, "rclone/rclone:latest", sub, path)
}

// pipe runs `docker <from>` | `docker <to>`, returning the first failure
// with the failing side's stderr.
func (c *Client) pipe(ctx context.Context, from, to []string) error {
	return c.pipeInto(ctx, from, c, to)
}

// pipeInto is pipe with the receiving side on another server.
func (c *Client) pipeInto(ctx context.Context, from []string, receiver *Client, to []string) error {
	src := exec.CommandContext(ctx, "docker", from...)
	dst := exec.CommandContext(ctx, "docker", to...)
	src.Env, dst.Env = c.env(), receiver.env()
	var srcErr, dstErr diagnosticTail
	src.Stderr, dst.Stderr = &srcErr, &dstErr

	out, err := src.StdoutPipe()
	if err != nil {
		return err
	}
	dst.Stdin = out
	if err := src.Start(); err != nil {
		return err
	}
	if err := dst.Start(); err != nil {
		_ = src.Process.Kill()
		_ = src.Wait()
		return err
	}
	// The destination inherited its own read descriptor. If we keep the
	// parent's copy open, a failed destination can leave the source blocked
	// forever trying to write to a full pipe.
	_ = out.Close()
	dstWait := dst.Wait()
	if dstWait != nil {
		_ = src.Process.Kill()
	}
	srcWait := src.Wait()
	if dstWait != nil {
		return fmt.Errorf("destination: %w: %s (source: %s)", dstWait, dstErr.String(), srcErr.String())
	}
	if srcWait != nil {
		return fmt.Errorf("source: %w: %s", srcWait, srcErr.String())
	}
	return nil
}

// BackupVolume streams a whole volume as a tar.gz into a remote file.
// tar rather than `rclone copy` because S3 keeps no owners or modes, and
// some modules refuse to start without them (OpenLDAP wants its data
// owned by its own user).
func (c *Client) BackupVolume(ctx context.Context, volume, network string, env map[string]string, dst string) error {
	if c.Host != "" {
		// Another server can't reach the backup destination: stream through here.
		here := &Client{}
		tar := []string{"run", "--rm", "-v", volume + ":/data:ro", "busybox", "tar", "czf", "-", "-C", "/data", "."}
		if err := c.pipeInto(ctx, tar, here, rcloneArgs(network, env, "rcat", dst+".new")); err != nil {
			return fmt.Errorf("volume %s: %w", volume, err)
		}
		_, err := here.Rclone(ctx, network, env, "moveto", dst+".new", dst)
		return err
	}
	return c.volumeTar(ctx, volume, ":ro", network, env,
		// Same reason as the database dump: a tar that fails half-way must not
		// replace the last good archive, so it goes to a temporary name first
		// and is only moved into place if tar finished (pipefail).
		`tar czf - -C /data . | rclone rcat "$REMOTE.new" && rclone moveto "$REMOTE.new" "$REMOTE"`, dst)
}

// RestoreVolume unpacks a BackupVolume archive into volume (created if it
// doesn't exist yet), keeping the archived owners and modes.
func (c *Client) RestoreVolume(ctx context.Context, volume, network string, env map[string]string, src string) error {
	if c.Host != "" {
		untar := []string{"run", "--rm", "-i", "-v", volume + ":/data", "--entrypoint", "tar", "rclone/rclone:latest",
			"xzpf", "-", "--numeric-owner", "-C", "/data"}
		if err := (&Client{}).pipeInto(ctx, rcloneArgs(network, env, "cat", src), c, untar); err != nil {
			return fmt.Errorf("volume %s: %w", volume, err)
		}
		return nil
	}
	return c.volumeTar(ctx, volume, "", network, env,
		`rclone cat "$REMOTE" | tar xzpf - --numeric-owner -C /data`, src)
}

func (c *Client) volumeTar(ctx context.Context, volume, mode, network string, env map[string]string, script, remote string) error {
	args := []string{"run", "--rm", "--network", network, "-v", volume + ":/data" + mode, "-e", "REMOTE=" + remote}
	for k, v := range env {
		args = append(args, "-e", k+"="+v)
	}
	args = append(args, "--entrypoint", "sh", "rclone/rclone:latest", "-c", "set -o pipefail 2>/dev/null; "+script)
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Env = c.env()
	var output diagnosticTail
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("volume %s: %w: %s", volume, err, output.String())
	}
	return nil
}

// ContainerState is one container of a compose project as Docker reports
// it right now.
type ContainerState struct {
	Name     string
	State    string // running, exited, restarting, paused, created, dead
	Health   string // healthy, unhealthy, starting, or "" when it has no healthcheck
	ExitCode int
	// OneShot marks a setup step (restart: "no") that is expected to run
	// once and exit, as opposed to a service that should always be up.
	OneShot bool
}

// ProjectContainers lists every container (including stopped ones) of a
// compose project.
func (c *Client) ProjectContainers(ctx context.Context, project string) ([]ContainerState, error) {
	ids, err := c.output(ctx, "ps", "-aq", "--filter", "label=com.docker.compose.project="+project)
	if err != nil {
		return nil, err
	}
	fields := strings.Fields(ids)
	if len(fields) == 0 {
		return nil, nil
	}
	out, err := c.output(ctx, append([]string{"inspect", "--format",
		`{{.Name}}|{{.State.Status}}|{{if .State.Health}}{{.State.Health.Status}}{{end}}|{{.State.ExitCode}}|{{.HostConfig.RestartPolicy.Name}}`}, fields...)...)
	if err != nil {
		return nil, err
	}
	var res []ContainerState
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		p := strings.Split(line, "|")
		if len(p) != 5 {
			continue
		}
		code, _ := strconv.Atoi(p[3])
		res = append(res, ContainerState{
			Name: strings.TrimPrefix(p[0], "/"), State: p[1], Health: p[2], ExitCode: code,
			OneShot: p[4] == "no" || p[4] == "",
		})
	}
	return res, nil
}

func (c *Client) output(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Env = c.env()
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("docker %s: %w", args[0], err)
	}
	return string(out), nil
}

// FreeDiskGB is the free space where Docker keeps its data.
func (c *Client) FreeDiskGB(ctx context.Context) (float64, error) {
	out, err := c.output(ctx, "run", "--rm", "busybox", "df", "-Pk", "/")
	if err != nil {
		return 0, err
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	fields := strings.Fields(lines[len(lines)-1])
	if len(fields) < 4 {
		return 0, fmt.Errorf("unexpected df output")
	}
	kb, err := strconv.ParseFloat(fields[3], 64)
	return math.Round(kb/1024/1024*10) / 10, err
}

// TarVolumeToFile writes a gzip tar of a volume to a file (owners and modes
// kept) — the local safety copy taken before a module update.
func (c *Client) TarVolumeToFile(ctx context.Context, volume, path string) error {
	// Docker would otherwise create an empty volume for a missing source.
	if err := c.run(ctx, "", "volume", "inspect", "--format", "{{.Name}}", volume); err != nil {
		return fmt.Errorf("check volume %s: %w", volume, err)
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".volume-*.partial")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	cmd := exec.CommandContext(ctx, "docker", "run", "--rm", "-v", volume+":/data:ro", "busybox", "tar", "czf", "-", "-C", "/data", ".")
	cmd.Env = c.env()
	cmd.Stdout = f
	var stderr diagnosticTail
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		f.Close()
		return fmt.Errorf("tar volume %s: %w: %s", volume, err, strings.TrimSpace(stderr.String()))
	}
	if err := f.Close(); err != nil {
		return err
	}
	// A collision must fail the update without replacing a completed copy.
	return os.Link(f.Name(), path)
}

// SupportAccessSpec describes the helper container that holds one support
// session's tunnel open (see support-access/).
type SupportAccessSpec struct {
	Name, Image string
	Env         map[string]string
}

// StartSupportAccess runs the support helper detached. It is never restarted
// by Docker (restart policy "no"), so a reboot or a Docker restart ends the
// session instead of silently reopening it. It gets the Docker socket so
// support can read logs and inspect services, which is exactly what the
// client's admin is allowing.
func (c *Client) StartSupportAccess(ctx context.Context, sp SupportAccessSpec) error {
	args := []string{"run", "-d", "--name", sp.Name, "--restart", "no", "--memory", "128m",
		"-v", "/var/run/docker.sock:/var/run/docker.sock"}
	for k, v := range sp.Env {
		args = append(args, "-e", k+"="+v)
	}
	args = append(args, sp.Image)
	return c.run(ctx, "", args...)
}

// RemoveContainer force-removes a container; one that does not exist is fine.
func (c *Client) RemoveContainer(ctx context.Context, name string) error {
	if err := c.run(ctx, "", "rm", "-f", name); err != nil && !strings.Contains(err.Error(), "No such container") {
		return err
	}
	return nil
}

// ContainerRunning reports whether the named container is up.
func (c *Client) ContainerRunning(ctx context.Context, name string) bool {
	out, err := c.output(ctx, "inspect", "-f", "{{.State.Running}}", name)
	return err == nil && strings.TrimSpace(out) == "true"
}

// ComposeSource says which folder, project and compose files on the host a
// container was started from.
func (c *Client) ComposeSource(ctx context.Context, container string) (dir, project, files string, err error) {
	out, err := c.output(ctx, "inspect", "-f", `{{index .Config.Labels "com.docker.compose.project.working_dir"}}|{{index .Config.Labels "com.docker.compose.project"}}|{{index .Config.Labels "com.docker.compose.project.config_files"}}`, container)
	if err != nil {
		return "", "", "", err
	}
	parts := strings.SplitN(strings.TrimSpace(out), "|", 3)
	if len(parts) != 3 {
		return "", "", "", fmt.Errorf("unexpected labels on %s", container)
	}
	return parts[0], parts[1], strings.ReplaceAll(parts[2], ",", ":"), nil
}

// StartUpdater runs the update helper detached, with the install folder at the
// same path as on the host so Compose resolves its folders as it would there.
func (c *Client) StartUpdater(ctx context.Context, name, image, dir string, env map[string]string) error {
	args := []string{"run", "-d", "--name", name, "--restart", "no", "--memory", "256m",
		"-v", "/var/run/docker.sock:/var/run/docker.sock", "-v", dir + ":" + dir}
	for k, v := range env {
		args = append(args, "-e", k+"="+v)
	}
	return c.run(ctx, "", append(args, image)...)
}
