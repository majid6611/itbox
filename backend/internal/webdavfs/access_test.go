package webdavfs

import (
	"errors"
	"strings"
	"testing"
)

func TestResolveAllowsOwnGroupShared(t *testing.T) {
	for in, want := range map[string]string{
		"alice":          "/alice",
		"alice/a/b":      "/alice/a/b",
		"/alice/a/b/":    "/alice/a/b",
		"sales/plans":    "/sales/plans",
		"shared":         "/shared",
		"shared/x y/z#1": "/shared/x y/z#1",
		"alice/100%25":   "/alice/100%25",   // already decoded by the API layer: a literal name, never decoded again
		"alice/%2e%2e/x": "/alice/%2e%2e/x", // a folder literally named %2e%2e, harmless once the client encodes it
	} {
		got, err := Resolve(in, "alice", []string{"sales"})
		if err != nil || got != want {
			t.Errorf("Resolve(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestResolveRejects(t *testing.T) {
	for _, in := range []string{
		"../bob", "alice/../bob", "%2e%2e/bob", "%252e%252e/bob",
		"alice\\..\\bob", "/bob", "bob/x", ".trash/alice", ".trash", "alice/\x00",
		"hr/x", "alice//x", "//alice", "alice/./x", "alice/..", "..",
	} {
		if got, err := Resolve(in, "alice", []string{"sales"}); !errors.Is(err, ErrNotAllowed) {
			t.Errorf("Resolve(%q) = %q, %v; want ErrNotAllowed", in, got, err)
		}
	}
}

func TestResolveNoGroup(t *testing.T) {
	if _, err := Resolve("", "alice", nil); err != nil {
		t.Errorf("the root is always allowed: %v", err)
	}
	if got, err := Resolve("/", "alice", nil); err != nil || got != "" {
		t.Errorf("Resolve(\"/\") = %q, %v; want the empty root", got, err)
	}
	if _, err := Resolve("/x", "alice", nil); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("an empty group must not match anything: %v", err)
	}
	if got := Roots("alice", nil); strings.Join(got, ",") != "alice,shared" {
		t.Errorf("Roots without a group = %v", got)
	}
	if got := Roots("alice", []string{"sales"}); strings.Join(got, ",") != "alice,sales,shared" {
		t.Errorf("Roots with a group = %v", got)
	}
}

// The browser's rule and the drive's rules must agree on who may see what.
func TestResolveMatchesRulesFor(t *testing.T) {
	users := []string{"alice", "bob", "carol"}
	groups := []string{"sales", "hr"}
	for _, self := range users {
		for _, mine := range [][]string{nil, {"sales"}, {"hr"}, {"sales", "hr"}} {
			rules := rulesFor(self, users, mine, groups)
			for _, top := range append(append([]string{sharedFolder, TrashFolder}, users...), groups...) {
				perm := "R" // root default for an unlisted name is the "/" rule: read-only listing
				for _, r := range rules {
					if r.Path == "/"+top+"/" {
						perm = r.Permissions
					}
				}
				_, err := Resolve(top+"/file.txt", self, mine)
				if allowed := err == nil; allowed != (perm == "CRUD") {
					t.Errorf("self=%s groups=%v top=%s: browser allowed=%v but drive permission=%s", self, mine, top, allowed, perm)
				}
			}
		}
	}
}

// Someone in two groups gets both folders, on the web and on a mapped drive.
func TestSeveralGroups(t *testing.T) {
	mine := []string{"partners", "payroll"}
	if got := strings.Join(Roots("nadia", mine), ","); got != "nadia,partners,payroll,shared" {
		t.Errorf("Roots = %s", got)
	}
	for _, p := range []string{"partners/a", "payroll/a"} {
		if _, err := Resolve(p, "nadia", mine); err != nil {
			t.Errorf("%s refused: %v", p, err)
		}
	}
	if _, err := Resolve("accounting/a", "nadia", mine); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("accounting must stay closed: %v", err)
	}
	got := map[string]string{}
	for _, r := range rulesFor("nadia", []string{"nadia"}, mine, []string{"accounting", "partners", "payroll"}) {
		got[r.Path] = r.Permissions
	}
	if got["/partners/"] != "CRUD" || got["/payroll/"] != "CRUD" || got["/accounting/"] != "none" {
		t.Errorf("drive rules = %v", got)
	}
}
