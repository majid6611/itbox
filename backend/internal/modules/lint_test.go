package modules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The rules every module's compose file has to follow to be reliable on a
// customer's server. They are checked here so a new module (or an edit) can't
// quietly break them:
//   - every service caps its log size (a chatty container can't fill the disk),
//   - every long-running service has a memory ceiling (one module can't starve
//     the others) and a restart policy (it comes back after a crash),
//   - every image is pinned — no ":latest", no untagged image — so the same
//     version is installed today and in six months.
func TestModuleComposeFilesFollowTheReliabilityRules(t *testing.T) {
	files, err := filepath.Glob("../../../modules/*/docker-compose.yaml")
	if err != nil || len(files) == 0 {
		t.Fatalf("no module compose files found: %v", err)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Services map[string]struct {
				Image    string `yaml:"image"`
				Restart  string `yaml:"restart"`
				MemLimit any    `yaml:"mem_limit"`
				Logging  any    `yaml:"logging"`
			} `yaml:"services"`
		}
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		module := filepath.Base(filepath.Dir(f))
		for name, svc := range doc.Services {
			where := module + "/" + name
			if svc.Logging == nil {
				t.Errorf("%s: no log size limit (add `logging: *logging`)", where)
			}
			if svc.Image == "" {
				t.Errorf("%s: no image", where)
			} else if !pinned(svc.Image) {
				t.Errorf("%s: image %q is not pinned to a version", where, svc.Image)
			}
			if svc.Restart == "unless-stopped" && svc.MemLimit == nil {
				t.Errorf("%s: long-running service has no mem_limit", where)
			}
			if svc.Restart == "" {
				t.Errorf("%s: no restart policy", where)
			}
		}
	}
}

// pinned reports whether an image reference names a version: a digest, or a
// tag other than "latest".
func pinned(image string) bool {
	if strings.Contains(image, "@sha256:") {
		return true
	}
	// Strip a registry host:port so its colon isn't mistaken for a tag.
	name := image[strings.LastIndex(image, "/")+1:]
	i := strings.LastIndex(name, ":")
	return i >= 0 && name[i+1:] != "latest" && name[i+1:] != ""
}
