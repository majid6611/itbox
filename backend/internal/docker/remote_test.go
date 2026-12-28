package docker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeDocker records each call with the server it was aimed at.
func fakeDocker(t *testing.T) func() string {
	bin := t.TempDir()
	log := filepath.Join(bin, "calls")
	script := "#!/bin/sh\necho \"${DOCKER_HOST:-main} $*\" >> " + log + "\ncase \"$*\" in *tar*czf*) echo data ;; *rcat*) /bin/cat >/dev/null ;; *xzpf*) /bin/cat >/dev/null ;; esac\n"
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	return func() string {
		raw, _ := os.ReadFile(log)
		os.Remove(log)
		return string(raw)
	}
}

func TestVolumesOfAnotherServerTravelThroughThisOne(t *testing.T) {
	calls := fakeDocker(t)
	worker := NewClient().On("ssh://root@10.77.0.2")

	if err := worker.BackupVolume(t.Context(), "v", "net", nil, "s3:b/v.tar.gz"); err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(calls()), "\n") {
		onWorker := strings.HasPrefix(line, "ssh://root@10.77.0.2 ")
		if wants := strings.Contains(line, "-v v:/data"); onWorker != wants {
			t.Errorf("wrong server: %s", line)
		}
		// The backup destination is only reachable from the main server.
		if strings.Contains(line, "-v v:/data") && strings.Contains(line, "--network") {
			t.Errorf("worker asked to reach the destination: %s", line)
		}
	}

	if err := worker.RestoreVolume(t.Context(), "v", "net", nil, "s3:b/v.tar.gz"); err != nil {
		t.Fatal(err)
	}
	got := calls()
	if !strings.Contains(got, "main run --rm -i --network net") || !strings.Contains(got, "ssh://root@10.77.0.2 run --rm -i -v v:/data") {
		t.Errorf("restore: %s", got)
	}

	// The main server's own volumes go as before.
	if err := NewClient().BackupVolume(t.Context(), "v", "net", nil, "s3:b/v.tar.gz"); err != nil {
		t.Fatal(err)
	}
	if got := calls(); !strings.HasPrefix(got, "main run --rm --network net -v v:/data:ro") {
		t.Errorf("local backup changed: %s", got)
	}
}

func TestRenderCanAddAnOverrideAndTakeItAway(t *testing.T) {
	catalog, project := t.TempDir(), filepath.Join(t.TempDir(), "voip")
	os.WriteFile(filepath.Join(catalog, "docker-compose.yaml"), []byte("services: {}\n"), 0644)
	for _, override := range []string{"services: {a: {}}\n", "services: {b: {}}\n", "", ""} {
		if _, err := RenderCompose(catalog, "docker-compose.yaml", project, nil, override); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(project, "docker-compose.override.yaml"))
		if override == "" {
			if !os.IsNotExist(err) {
				t.Fatalf("override left behind: %q %v", got, err)
			}
		} else if string(got) != override {
			t.Fatalf("override = %q", got)
		}
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(project), ".render-*"))
	if len(left) != 0 {
		t.Errorf("staging folders left: %v", left)
	}
}
