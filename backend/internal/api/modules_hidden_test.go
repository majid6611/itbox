package api

import (
	"testing"

	"it-platform/backend/internal/modules"
)

func TestHiddenModulesAreNotOfferedUnlessInstalled(t *testing.T) {
	email, err := modules.LoadManifest("../../../modules/email")
	if err != nil || !email.Hidden {
		t.Fatalf("the Email module should be hidden: %v", err)
	}
	catalog := []*modules.Manifest{email, {ID: "wiki"}}
	for status, want := range map[string]int{"not_installed": 1, "running": 2, "stopped": 2, "error": 2} {
		shown, kept := offered(catalog, []modules.Status{{ModuleID: "email", Status: status}, {ModuleID: "wiki", Status: "not_installed"}})
		if len(shown) != want || len(kept) != want {
			t.Errorf("%s: %d modules and %d statuses shown, want %d", status, len(shown), len(kept), want)
		}
	}
}
