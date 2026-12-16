package webdavfs

import "testing"

func TestFolderRulesFollowMembership(t *testing.T) {
	cfg := config{Users: []configUser{{Username: "alice"}, {Username: "local-admin", Permissions: "CRUD"}}}
	for _, group := range []string{"sales", "hr", ""} {
		applyRules(&cfg, []string{"alice", "bob"}, map[string]string{"alice": group}, []string{"sales", "hr"})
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
