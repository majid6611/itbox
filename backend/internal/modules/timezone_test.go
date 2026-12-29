package modules

import (
	"os"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

// Whatever shows or records a clock time follows the time zone and the clock
// rules of the Linux machine it runs on.
func TestServicesFollowTheLinuxTimeZone(t *testing.T) {
	want := map[string][]string{
		"../../../docker-compose.yaml": {"backend"},
	}
	for module, services := range map[string][]string{
		"ai-assistant": {"ai"}, "assets": {"assets"}, "calendar-radicale": {"radicale"},
		"chat": {"chat"}, "email": {"app"}, "meeting-transcripts": {"app"},
		"network-devices": {"devices", "scanner"}, "tasks": {"app"},
		"voip": {"voip", "asterisk"}, "wiki": {"wiki"},
	} {
		want["../../../modules/"+module+"/docker-compose.yaml"] = services
	}
	for file, services := range want {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Services map[string]struct {
				Volumes     []string `yaml:"volumes"`
				Environment any      `yaml:"environment"`
			} `yaml:"services"`
		}
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		for _, name := range services {
			// A zone chosen in Settings overrides the machine's, in modules.
			if file != "../../../docker-compose.yaml" {
				env, _ := doc.Services[name].Environment.(map[string]any)
				list, _ := doc.Services[name].Environment.([]any)
				if env["TZ"] != "${ITBOX_TZ:-:/etc/localtime}" && !slices.Contains(list, any("TZ=${ITBOX_TZ:-:/etc/localtime}")) {
					t.Errorf("%s: %s does not take the chosen zone", file, name)
				}
			}
			for _, mount := range []string{"/etc/localtime:/etc/localtime:ro", "/usr/share/zoneinfo:/usr/share/zoneinfo:ro"} {
				if !slices.Contains(doc.Services[name].Volumes, mount) {
					t.Errorf("%s: %s does not mount %s", file, name, mount)
				}
			}
		}
	}
}
