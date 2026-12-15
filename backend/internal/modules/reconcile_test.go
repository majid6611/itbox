package modules

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"it-platform/backend/internal/db"
	"it-platform/backend/internal/docker"
	"it-platform/backend/internal/testdb"
)

func TestReconcileStartsOnlyDownModulesDirectoryFirst(t *testing.T) {
	down := map[string]bool{"wiki": true, "ldap-openldap": true, "chat": false, "voip": true}
	var started []string
	reconcile(context.Background(), []string{"wiki", "chat", "voip", "ldap-openldap"},
		func(id string) (bool, error) { return !down[id], nil },
		func(id string) error {
			started = append(started, id)
			if id == "voip" {
				return errors.New("boom") // a failure must not stop the others
			}
			return nil
		},
		func(id string) string { return id })

	want := []string{"ldap-openldap", "wiki", "voip"}
	if !reflect.DeepEqual(started, want) {
		t.Fatalf("started %v, want %v", started, want)
	}
}

func TestReconcileLeavesModulesItCannotCheck(t *testing.T) {
	var started []string
	reconcile(context.Background(), []string{"wiki"},
		func(string) (bool, error) { return false, errors.New("docker unreachable") },
		func(id string) error { started = append(started, id); return nil },
		func(id string) string { return id })
	if len(started) != 0 {
		t.Fatalf("started %v although Docker couldn't be asked", started)
	}
}

func TestRecoverySelection(t *testing.T) {
	for _, tc := range []struct {
		state docker.ContainerState
		want  bool
	}{
		{docker.ContainerState{State: "running", Health: "starting"}, false},
		{docker.ContainerState{State: "running", Health: "unhealthy"}, false},
		{docker.ContainerState{State: "paused"}, false},
		{docker.ContainerState{State: "restarting"}, false},
		{docker.ContainerState{State: "exited", OneShot: true}, false},
		{docker.ContainerState{State: "exited", OneShot: true, ExitCode: 1}, true},
		{docker.ContainerState{State: "exited"}, true},
		{docker.ContainerState{State: "dead"}, true},
	} {
		if got := needsRecovery([]docker.ContainerState{tc.state}); got != tc.want {
			t.Errorf("%+v: recovery=%v", tc.state, got)
		}
	}
	if !needsRecovery(nil) {
		t.Fatal("missing project should be recovered")
	}
}

func TestRecoveryRespectsNewerOperatorDecision(t *testing.T) {
	ctx, pool := t.Context(), testdb.New(t)
	if err := db.Migrate(ctx, pool, "", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO installed_modules(module_id,status) VALUES ('wiki','stopped'),('chat','error')"); err != nil {
		t.Fatal(err)
	}
	m := &Manager{db: pool}
	for _, id := range []string{"wiki", "chat", "missing"} {
		if err := m.recoverModule(ctx, id); !errors.Is(err, errRecoverySkipped) {
			t.Fatalf("%s: %v", id, err)
		}
	}
}

func TestReconcileCancellationDuringCheck(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reconcile(ctx, []string{"wiki"}, func(string) (bool, error) { cancel(); return false, nil }, func(string) error { t.Fatal("started after cancellation"); return nil }, func(id string) string { return id })
}
