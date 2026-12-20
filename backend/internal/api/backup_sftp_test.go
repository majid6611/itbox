package api

import (
	"strings"
	"testing"
)

func TestCheckSFTPFields(t *testing.T) {
	good := BackupConfig{SFTPHost: " nas.office.local ", SFTPPort: 22, SFTPUser: "bk", SFTPPassword: "x", SFTPPath: "/backups/itbox/"}
	folder, err := checkSFTPFields(&good)
	if err != nil || folder != "/backups/itbox" || good.SFTPHost != "nas.office.local" {
		t.Fatalf("good config rejected or not cleaned: %q %v %+v", folder, err, good)
	}
	for name, mutate := range map[string]func(*BackupConfig){
		"no host":      func(c *BackupConfig) { c.SFTPHost = "" },
		"url as host":  func(c *BackupConfig) { c.SFTPHost = "sftp://nas" },
		"user@ host":   func(c *BackupConfig) { c.SFTPHost = "bk@nas" },
		"port 0":       func(c *BackupConfig) { c.SFTPPort = 0 },
		"port too big": func(c *BackupConfig) { c.SFTPPort = 70000 },
		"no user":      func(c *BackupConfig) { c.SFTPUser = " " },
		"no password":  func(c *BackupConfig) { c.SFTPPassword = "" },
		"no folder":    func(c *BackupConfig) { c.SFTPPath = " / " },
		"dotdot":       func(c *BackupConfig) { c.SFTPPath = "/a/../b" },
	} {
		c := BackupConfig{SFTPHost: "nas", SFTPPort: 22, SFTPUser: "bk", SFTPPassword: "x", SFTPPath: "/b"}
		mutate(&c)
		if _, err := checkSFTPFields(&c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestObscureRclonePasswordIsRandomAndUnreadable(t *testing.T) {
	a, err := obscureRclonePassword("Sftp-Pass-1")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := obscureRclonePassword("Sftp-Pass-1")
	if a == b || strings.Contains(a, "Sftp") {
		t.Fatalf("obscured form should differ every time and hide the password: %q %q", a, b)
	}
}
