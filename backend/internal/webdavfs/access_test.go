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
		got, err := Resolve(in, "alice", "sales")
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
		if got, err := Resolve(in, "alice", "sales"); !errors.Is(err, ErrNotAllowed) {
			t.Errorf("Resolve(%q) = %q, %v; want ErrNotAllowed", in, got, err)
		}
	}
}

func TestResolveNoGroup(t *testing.T) {
	if _, err := Resolve("", "alice", ""); err != nil {
		t.Errorf("the root is always allowed: %v", err)
	}
	if got, err := Resolve("/", "alice", ""); err != nil || got != "" {
		t.Errorf("Resolve(\"/\") = %q, %v; want the empty root", got, err)
	}
	if _, err := Resolve("/x", "alice", ""); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("an empty group must not match anything: %v", err)
	}
	if got := Roots("alice", ""); strings.Join(got, ",") != "alice,shared" {
		t.Errorf("Roots without a group = %v", got)
	}
	if got := Roots("alice", "sales"); strings.Join(got, ",") != "alice,sales,shared" {
		t.Errorf("Roots with a group = %v", got)
	}
}

// The browser's rule and the drive's rules must agree on who may see what.
func TestResolveMatchesRulesFor(t *testing.T) {
	users := []string{"alice", "bob", "carol"}
	groups := []string{"sales", "hr"}
	for _, self := range users {
		for _, group := range append([]string{""}, groups...) {
			rules := rulesFor(self, users, group, groups)
			for _, top := range append(append([]string{sharedFolder, TrashFolder}, users...), groups...) {
				perm := "R" // root default for an unlisted name is the "/" rule: read-only listing
				for _, r := range rules {
					if r.Path == "/"+top+"/" {
						perm = r.Permissions
					}
				}
				_, err := Resolve(top+"/file.txt", self, group)
				if allowed := err == nil; allowed != (perm == "CRUD") {
					t.Errorf("self=%s group=%q top=%s: browser allowed=%v but drive permission=%s", self, group, top, allowed, perm)
				}
			}
		}
	}
}
