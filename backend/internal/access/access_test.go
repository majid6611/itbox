package access

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"it-platform/backend/internal/db"
	"it-platform/backend/internal/directory"
	"it-platform/backend/internal/testdb"
)

type fakeDirectory struct {
	groups []directory.Group
	err    error
	calls  int
}

func (f *fakeDirectory) list(context.Context) ([]directory.Group, error) {
	f.calls++
	return f.groups, f.err
}

func setup(t *testing.T, off ...Off) (*Checker, *fakeDirectory, *pgxpool.Pool) {
	t.Helper()
	pool := testdb.New(t)
	if err := db.Migrate(t.Context(), pool, "", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	f := &fakeDirectory{groups: []directory.Group{
		{Name: "a", Members: []string{"dana"}},
		{Name: "b", Members: []string{"dana", "sam"}},
	}}
	c := New(pool, f.list)
	if err := c.Replace(t.Context(), Modules, off); err != nil {
		t.Fatal(err)
	}
	return c, f, pool
}

func allowed(t *testing.T, c *Checker, user, module string) bool {
	t.Helper()
	ok, err := c.Allowed(t.Context(), user, module)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestNothingOffNeverAsksDirectory(t *testing.T) {
	c, f, _ := setup(t)
	f.err = errors.New("directory down")
	if !allowed(t, c, "dana", "chat") || f.calls != 0 {
		t.Fatalf("calls=%d", f.calls)
	}
}

func TestAnyGroupAllows(t *testing.T) {
	c, _, _ := setup(t, Off{"a", "chat"})
	if !allowed(t, c, "dana", "chat") {
		t.Fatal("group b has chat")
	}
}

func TestEveryGroupOffDenies(t *testing.T) {
	c, _, _ := setup(t, Off{"a", "chat"}, Off{"b", "chat"})
	if allowed(t, c, "dana", "chat") || !allowed(t, c, "dana", "wiki") {
		t.Fatal("want chat denied, wiki allowed")
	}
	got, err := c.Denied(t.Context(), "dana")
	if err != nil || !slices.Equal(got, []string{"chat"}) {
		t.Fatalf("%v %v", got, err)
	}
	users, err := c.DeniedUsers(t.Context(), "chat")
	if err != nil || !slices.Equal(users, []string{"dana", "sam"}) {
		t.Fatalf("%v %v", users, err)
	}
}

func TestNoGroupGetsEverything(t *testing.T) {
	c, _, _ := setup(t, Off{"a", "chat"}, Off{"b", "chat"})
	got, err := c.Denied(t.Context(), "nobody")
	if err != nil || len(got) != 0 {
		t.Fatalf("%v %v", got, err)
	}
}

func TestUngovernedNeverDenied(t *testing.T) {
	c, _, pool := setup(t)
	if _, err := pool.Exec(t.Context(), `INSERT INTO module_access_off VALUES ('a','video-jitsi'),('b','video-jitsi')`); err != nil {
		t.Fatal(err)
	}
	c.Invalidate()
	if !allowed(t, c, "dana", "video-jitsi") {
		t.Fatal("video is never checked")
	}
}

func TestDirectoryDownRefusesOnlyWhenSomethingOff(t *testing.T) {
	c, f, _ := setup(t, Off{"a", "chat"})
	f.err = errors.New("directory down")
	ok, err := c.Allowed(t.Context(), "dana", "chat")
	if ok || err == nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
}

func TestUsernameCaseIgnored(t *testing.T) {
	c, _, _ := setup(t, Off{"a", "chat"}, Off{"b", "chat"})
	if allowed(t, c, "DANA", "chat") {
		t.Fatal("capitals must not get round the rule")
	}
}

func TestCacheAndInvalidate(t *testing.T) {
	c, f, _ := setup(t, Off{"a", "chat"})
	if !allowed(t, c, "dana", "chat") {
		t.Fatal("allowed through b")
	}
	f.groups = f.groups[:1]
	if !allowed(t, c, "dana", "chat") {
		t.Fatal("expected the cached membership")
	}
	c.Invalidate()
	if allowed(t, c, "dana", "chat") {
		t.Fatal("expected the new membership")
	}
}

func TestReplaceKeepsOtherModules(t *testing.T) {
	c, _, _ := setup(t, Off{"a", "chat"}, Off{"a", "wiki"})
	if err := c.Replace(t.Context(), []string{"chat"}, nil); err != nil {
		t.Fatal(err)
	}
	got, err := c.List(t.Context())
	if err != nil || !slices.Equal(got, []Off{{"a", "wiki"}}) {
		t.Fatalf("%v %v", got, err)
	}
}

func TestDeleteGroup(t *testing.T) {
	c, _, _ := setup(t, Off{"a", "chat"}, Off{"b", "chat"})
	if err := c.DeleteGroup(t.Context(), "a"); err != nil {
		t.Fatal(err)
	}
	got, err := c.List(t.Context())
	if err != nil || !slices.Equal(got, []Off{{"b", "chat"}}) {
		t.Fatalf("%v %v", got, err)
	}
}

func TestNilCheckerAllows(t *testing.T) {
	var c *Checker
	if !allowed(t, c, "dana", "chat") {
		t.Fatal("nil checker")
	}
	c.Invalidate()
}

func TestAssistantCanBeTurnedOffPerGroup(t *testing.T) {
	if !Governed("ai-assistant") {
		t.Error("the AI assistant has a tick box per group")
	}
}
