package api

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Wiki and chat attachments live in the storage module's bucket, not in the
// database or a volume the backup copies: they need their own round trip.
func TestDockerAttachmentRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	f := newBackupFixture(t, ctx)
	s, env, name := f.s, f.env, f.name
	for k, v := range f.env {
		if rest, ok := strings.CutPrefix(k, "RCLONE_CONFIG_BACKUP_"); ok {
			env["RCLONE_CONFIG_STORE_"+rest] = v
		}
	}
	const store, root = "store:live", "backup:fixture"
	rclone := func(args ...string) string {
		t.Helper()
		out, err := s.Docker.Rclone(ctx, name, env, args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	rclone("mkdir", store)
	rclone("mkdir", root)

	// Nothing attached yet: neither direction is an error.
	must(s.backupAttachments(ctx, name, env, store, root))
	must(s.restoreAttachments(ctx, name, env, root, store))

	f.files(`mkdir -p wiki/2 chat/24; echo page > "wiki/2/ab-year end.txt"; echo message > chat/24/scan.txt`)
	_, err := s.Docker.RunRcloneCopy(ctx, name, false, name, env, "/data", store)
	must(err)
	must(s.backupAttachments(ctx, name, env, store, root))

	// A later backup keeps what has since been deleted.
	rclone("purge", store+"/chat")
	must(s.backupAttachments(ctx, name, env, store, root))

	rclone("purge", store)
	rclone("mkdir", store)
	must(s.restoreAttachments(ctx, name, env, root, store))
	if got := rclone("cat", store+"/wiki/2/ab-year end.txt"); got != "page\n" {
		t.Fatalf("wiki attachment after restore: %q", got)
	}
	if got := rclone("cat", store+"/chat/24/scan.txt"); got != "message\n" {
		t.Fatalf("chat attachment after restore: %q", got)
	}
}
