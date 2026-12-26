package modules

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestOfficeSavesBeforeStopping(t *testing.T) {
	m, err := LoadManifest("../../../modules/office")
	if err != nil {
		t.Fatal(err)
	}
	var container string
	var args []string
	run := func(_ context.Context, c string, a ...string) (string, error) {
		container, args = c, a
		return "", errors.New("container is not running")
	}
	// A failure is only logged: a broken module must still be stoppable.
	runBeforeStop(t.Context(), m, func(service string) string { return "itp-office-" + service + "-1" }, run)
	if container != "itp-office-onlyoffice-1" || !reflect.DeepEqual(args, []string{"documentserver-prepare4shutdown.sh"}) {
		t.Errorf("ran %q %v", container, args)
	}
	container = ""
	runBeforeStop(t.Context(), &Manifest{ID: "wiki"}, func(string) string { return "x" }, run)
	runBeforeStop(t.Context(), nil, func(string) string { return "x" }, run)
	if container != "" {
		t.Error("ran something for a module without a hook")
	}
}
