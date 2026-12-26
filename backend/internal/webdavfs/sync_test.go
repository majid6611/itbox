package webdavfs

import (
	"context"
	"strings"
	"testing"
)

func TestFolderRulesFollowMembership(t *testing.T) {
	cfg := config{Users: []configUser{{Username: "alice"}, {Username: "local-admin", Permissions: "CRUD"}}}
	for _, group := range []string{"sales", "hr", ""} {
		applyRules(&cfg, []string{"alice", "bob"}, map[string][]string{"alice": strings.Fields(group)}, []string{"sales", "hr"})
		want := map[string]string{"/": "R", "/alice/": "CRUD", "/shared/": "CRUD", "/.trash/": "none", "/bob/": "none", "/sales/": "none", "/hr/": "none"}
		if group != "" {
			want["/"+group+"/"] = "CRUD"
		}
		for _, rule := range cfg.Users[0].Rules {
			if rule.Permissions != want[rule.Path] {
				t.Errorf("group %q: unexpected rule %+v", group, rule)
			}
			delete(want, rule.Path)
		}
		if len(want) != 0 || cfg.Users[0].Permissions != "none" || cfg.Users[1].Permissions != "CRUD" {
			t.Fatalf("missing rules %v or unexpected defaults", want)
		}
	}
}

type fakeVolume struct {
	file     string
	restarts int
}

func (f *fakeVolume) ReadVolumeFile(context.Context, string, string) (string, error) {
	return f.file, nil
}
func (f *fakeVolume) WriteVolumeFile(_ context.Context, _, _, content string) error {
	f.file = content
	return nil
}
func (f *fakeVolume) RestartContainer(context.Context, string) error { f.restarts++; return nil }

func TestMissingTrashRule(t *testing.T) {
	old := "address: 0.0.0.0\nusers:\n  - username: admin\n    password: x\n    permissions: CRUD\n  - username: alice\n    password: y\n    permissions: none\n    rules:\n      - path: /\n        permissions: R\n      - path: /alice/\n        permissions: CRUD\n"
	f := &fakeVolume{file: old}
	missing, err := MissingTrashRule(context.Background(), f, "v")
	if err != nil || !missing {
		t.Fatalf("a drive user without the .trash rule must be reported: %v %v", missing, err)
	}
	if f.restarts != 0 || f.file != old {
		t.Error("checking must not change or restart anything")
	}
	cfg, _ := readConfig(context.Background(), f, "v")
	applyRules(cfg, []string{"alice"}, map[string][]string{}, nil)
	if err := writeConfig(context.Background(), f, "v", "c", cfg); err != nil {
		t.Fatal(err)
	}
	if missing, err := MissingTrashRule(context.Background(), f, "v"); err != nil || missing {
		t.Errorf("after the rules are rebuilt nothing is missing: %v %v", missing, err)
	}
	noUsers := &fakeVolume{file: "address: 0.0.0.0\nusers:\n  - username: admin\n    password: x\n    permissions: CRUD\n"}
	if missing, _ := MissingTrashRule(context.Background(), noUsers, "v"); missing {
		t.Error("only the admin exists: no drive users, nothing to fix")
	}
}
