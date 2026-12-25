package modules

import "testing"

func TestMissingRequirement(t *testing.T) {
	installed := map[string]bool{}
	has := func(id string) bool { return installed[id] }
	need := []string{"fileshare-webdav"}
	if got := missingRequirement(need, has); got != "fileshare-webdav" {
		t.Fatalf("nothing installed: got %q", got)
	}
	installed["fileshare-webdav"] = true
	if got := missingRequirement(need, has); got != "" {
		t.Fatalf("installed: got %q", got)
	}
}

// The real catalog entry: what the platform relies on when it serves the editor.
func TestOfficeManifest(t *testing.T) {
	m, err := LoadManifest("../../../modules/office")
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Requires) != 1 || m.Requires[0] != "fileshare-webdav" {
		t.Errorf("requires = %v", m.Requires)
	}
	if len(m.PathRoutes) != 1 || m.PathRoutes[0] != (PathRoute{Path: "/office-editor", Service: "onlyoffice", Port: 80, StripPrefix: true}) {
		t.Errorf("path routes = %+v", m.PathRoutes)
	}
	if len(m.ConfigSchema) != 1 || m.ConfigSchema[0].Key != "jwt_secret" || !m.ConfigSchema[0].Hidden || m.ConfigSchema[0].Type != "secret" {
		t.Errorf("config = %+v", m.ConfigSchema)
	}
	if got := moduleMemory(m); got != 2<<30 {
		t.Errorf("memory ceiling = %d", got)
	}
}
