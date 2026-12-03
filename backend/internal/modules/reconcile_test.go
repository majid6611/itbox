package modules

import (
	"context"
	"errors"
	"reflect"
	"testing"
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
