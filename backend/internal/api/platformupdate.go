package api

// Updating the platform itself from the panel. The platform can't replace its
// own running containers, so a helper container (updater/) does the work and
// leaves its progress in a file both can see.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"it-platform/backend/internal/audit"
	"it-platform/backend/internal/db"
	"it-platform/backend/internal/syslog"
	"it-platform/backend/internal/version"
)

const (
	updaterName   = "itplatform-updater"
	updateStatus  = "update-status.json"
	latestKeptFor = 10 * time.Minute
)

var releaseTag = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)$`)

// newerVersion reports whether a is a later release than b.
func newerVersion(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range 3 {
		var n, m int
		if i < len(x) {
			n, _ = strconv.Atoi(x[i])
		}
		if i < len(y) {
			m, _ = strconv.Atoi(y[i])
		}
		if n != m {
			return n > m
		}
	}
	return false
}

// latestRelease is the highest vX.Y.Z tag among the repository's tags.
func latestRelease(ctx context.Context, url string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("release list answered %d", resp.StatusCode)
	}
	var tags []struct{ Name string }
	if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 2<<20)).Decode(&tags); err != nil {
		return "", err
	}
	latest := ""
	for _, t := range tags {
		if releaseTag.MatchString(t.Name) && (latest == "" || newerVersion(t.Name[1:], latest)) {
			latest = t.Name[1:]
		}
	}
	return latest, nil
}

func (s *Server) latestPlatform(ctx context.Context) (string, error) {
	url := os.Getenv("UPDATE_TAGS_URL")
	if url == "" {
		if s.UpdateRepo == "" {
			return "", nil
		}
		url = "https://api.github.com/repos/" + s.UpdateRepo + "/tags?per_page=100"
	}
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	if time.Since(s.latestAt) < latestKeptFor {
		return s.latest, nil
	}
	latest, err := latestRelease(ctx, url)
	if err != nil {
		return s.latest, err
	}
	s.latest, s.latestAt = latest, time.Now()
	return latest, nil
}

// PlatformUpdate is what the Settings page shows.
type PlatformUpdate struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	Available bool   `json:"available"`
	State     string `json:"state" doc:"empty, running, done or failed"`
	Message   string `json:"message"`
}

type updateFile struct {
	State   string `json:"state"`
	Target  string `json:"target"`
	Message string `json:"message"`
}

func (s *Server) writeUpdate(f updateFile) {
	data, _ := json.Marshal(f)
	if err := os.WriteFile(filepath.Join(s.SnapshotDir, updateStatus), data, 0o600); err != nil {
		syslog.Warn("platform", "Couldn't record the update's progress: %v", err)
	}
}

func (s *Server) updateProgress(ctx context.Context) updateFile {
	var f updateFile
	if data, err := os.ReadFile(filepath.Join(s.SnapshotDir, updateStatus)); err == nil {
		_ = json.Unmarshal(data, &f)
	}
	// A helper that is gone (server restarted, say) is not still working.
	if f.State == "running" && !s.startingUpdate.Load() && (s.Docker == nil || !s.Docker.ContainerRunning(ctx, updaterName)) {
		f.State, f.Message = "failed", "The update stopped before it finished. Try again."
	}
	return f
}

func (s *Server) platformUpdate(ctx context.Context) PlatformUpdate {
	latest, err := s.latestPlatform(ctx)
	if err != nil {
		syslog.Warn("platform", "Couldn't check for a new release: %v", err)
	}
	f := s.updateProgress(ctx)
	// A result about a release we have since moved past is old news.
	if f.State == "done" && f.Target != version.Version {
		f = updateFile{}
	}
	return PlatformUpdate{
		Current: version.Version, Latest: latest, Available: latest != "" && newerVersion(latest, version.Version),
		State: f.State, Message: f.Message,
	}
}

// startUpdate returns once the work has been accepted. Behind it the database is
// backed up, the copy tested, and the helper downloaded and run.
func (s *Server) startUpdate(ctx context.Context) error {
	latest, err := s.latestPlatform(ctx)
	if err != nil || latest == "" {
		return errors.New("Couldn't check for a new release. Check the server's internet connection.")
	}
	if !newerVersion(latest, version.Version) {
		return errors.New("This is already the newest release.")
	}
	if s.updateProgress(ctx).State == "running" || !s.startingUpdate.CompareAndSwap(false, true) {
		return errors.New("An update is already running.")
	}
	started := false
	defer func() {
		if !started {
			s.startingUpdate.Store(false)
		}
	}()
	// Where this install lives on the host, from the labels Compose put on us.
	self, _ := os.Hostname()
	dir, project, files, err := s.Docker.ComposeSource(ctx, self)
	if err != nil || dir == "" || project == "" {
		return errors.New("This server wasn't started with Docker Compose, so it can't be updated from here.")
	}
	image := os.Getenv("UPDATER_IMAGE")
	if image == "" {
		image = "majidphp/itbox-updater:" + latest
	}
	repo := os.Getenv("UPDATE_GIT_URL")
	if repo == "" {
		repo = "https://github.com/" + s.UpdateRepo + ".git"
	}
	env := map[string]string{"DIR": dir, "PROJECT": project, "TARGET": latest, "REPO_URL": repo, "COMPOSE_FILE": files, "FROM_VERSION": version.Version}
	s.writeUpdate(updateFile{State: "running", Target: latest, Message: "Backing up the database and testing the copy"})
	started = true
	go func() {
		defer s.startingUpdate.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Minute)
		defer cancel()
		dump, err := db.Snapshot(ctx, s.DatabaseURL, s.SnapshotDir, "before-upgrade")
		if err != nil {
			syslog.Error("platform", "Not updating, the database backup failed: %v", err)
			s.writeUpdate(updateFile{State: "failed", Target: latest, Message: "Couldn't back up the database and test the copy, so nothing was changed. See the system log."})
			return
		}
		env["DUMP"] = filepath.Base(dump)
		if err := s.Docker.RemoveContainer(ctx, updaterName); err != nil {
			syslog.Warn("platform", "Couldn't remove the last update helper: %v", err)
		}
		if err := s.Docker.StartUpdater(ctx, updaterName, image, dir, env); err != nil {
			syslog.Error("platform", "Couldn't start the update: %v", err)
			s.writeUpdate(updateFile{State: "failed", Target: latest, Message: "Couldn't download the update helper. Nothing was changed."})
		}
	}()
	return nil
}

type PlatformUpdateInput struct {
	SessionToken string `cookie:"itp_session"`
	ClientIP     string `header:"X-Real-IP"`
}

type PlatformUpdateOutput struct{ Body PlatformUpdate }

func registerPlatformUpdate(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "platform-update-status", Method: "GET", Path: "/api/platform/update",
		Summary: "The running release, the newest one, and how an update is going",
	}, func(ctx context.Context, in *PlatformUpdateInput) (*PlatformUpdateOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		return &PlatformUpdateOutput{Body: s.platformUpdate(ctx)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "platform-update-start", Method: "POST", Path: "/api/platform/update",
		Summary: "Update the platform to the newest release",
	}, func(ctx context.Context, in *PlatformUpdateInput) (*PlatformUpdateOutput, error) {
		email, err := s.requireAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		if err := s.startUpdate(ctx); err != nil {
			return nil, huma.Error409Conflict(err.Error())
		}
		out := s.platformUpdate(ctx)
		s.Audit.Record(audit.Entry{Actor: email, ActorKind: "admin", Action: "update-platform", IP: in.ClientIP, Status: 200, Detail: "to " + out.Latest})
		return &PlatformUpdateOutput{Body: out}, nil
	})
}
