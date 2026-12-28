package modules

import (
	"strings"
	"testing"
)

func TestModuleOnAnotherServerIsAddressedOverTheLink(t *testing.T) {
	got, err := remoteDatabaseURL("postgres://itm_voip:pw@postgres:5432/itplatform?sslmode=require")
	if err != nil || got != "postgres://itm_voip:pw@10.77.0.1:5432/itplatform?sslmode=disable" {
		t.Errorf("%s %v", got, err)
	}
	over := publishOnLink(&Manifest{PathRoutes: []PathRoute{{Service: "voip", Port: 8080}, {Service: "voip", Port: 8080}}}, "10.77.0.2")
	if over != "services:\n  voip:\n    ports:\n      - \"10.77.0.2:8080:8080\"\n" {
		t.Errorf("%q", over)
	}
	m, _ := accessManager(t)
	routes := m.pathRouteTargets("chat", []PathRoute{{Path: "/api/chat", Service: "chat", Port: 8080}}, "10.77.0.2")
	if routes[0].Upstream != "10.77.0.2:8080" {
		t.Errorf("%+v", routes)
	}
}

// Only what has been built for it may be offered another server.
func TestModulesAllowedOnAnotherServer(t *testing.T) {
	reg, err := NewRegistry("../../../modules")
	if err != nil {
		t.Fatal(err)
	}
	var remote []string
	for _, mf := range reg.List() {
		if !mf.Remote {
			continue
		}
		remote = append(remote, mf.ID)
		if len(mf.Routes) > 0 || mf.ComposeFile != "docker-compose.yaml" || (mf.NeedsDatabase && mf.Database == nil) || len(mf.Requires) > 0 {
			t.Errorf("%s can't run on another server yet", mf.ID)
		}
	}
	if strings.Join(remote, ",") != "voip" {
		t.Errorf("remote modules: %v", remote)
	}
}
