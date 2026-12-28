package api

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"it-platform/backend/internal/db"
	"it-platform/backend/internal/modules"
	"it-platform/backend/internal/proxy"
	"it-platform/backend/internal/syslog"
	"it-platform/backend/internal/testdb"
)

// Error messages carry file names and people's names. A monitoring report may
// only carry wording written in the code.
func TestReportLeavesNamesBehind(t *testing.T) {
	ctx, pool := t.Context(), testdb.New(t)
	if err := db.Migrate(ctx, pool, "", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	reg, err := modules.NewRegistry(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manager, err := modules.NewManager(ctx, reg, nil, proxy.NewManager(nil, t.TempDir(), "fixture"), pool, t.TempDir(), "localhost", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	syslog.Default = syslog.NewService(pool)
	defer func() { syslog.Default = nil }()

	const rclone = "ERROR : Smith John 2025 T1 return.pdf: Failed to copy"
	syslog.Error("platform", "backup finished with status error: %s", rclone)
	syslog.Warn("vpn-netbird", "Device removed from the VPN: %s (%s)", "Smith-laptop", "smith")
	internalError("restore the file", errors.New(rclone))
	// Modules write the table directly.
	if _, err := pool.Exec(ctx, `INSERT INTO system_log (level, source, message) VALUES ('error', 'chat', 'post in #smith-audit failed')`); err != nil {
		t.Fatal(err)
	}

	r, err := (&Server{DB: pool, Modules: manager, Registry: reg}).buildReport(ctx, licenceRow{})
	if err != nil {
		t.Fatal(err)
	}
	sent, _ := json.Marshal(r)
	if strings.Contains(strings.ToLower(string(sent)), "smith") {
		t.Fatalf("a name left the server: %s", sent)
	}
	var got []string
	for _, l := range r.Logs {
		got = append(got, l.Source+": "+l.Message)
	}
	want := []string{
		"platform: backup finished with status error: …",
		"vpn-netbird: Device removed from the VPN: … (…)",
		"platform: restore the file: …",
		"chat: Details stay on this server",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("report lines:\n%s", strings.Join(got, "\n"))
	}
}

func TestWaitingVPNDevicesAreNotNamedInReports(t *testing.T) {
	c := vpnWaitingCheck([]string{"Smith-laptop (smith)"})
	if !strings.Contains(c.Detail, "Smith-laptop") {
		t.Fatalf("the admin needs the name: %q", c.Detail)
	}
	if got := c.forReport().Detail; got != "1 device is waiting for approval" {
		t.Fatalf("in a report: %q", got)
	}
}
