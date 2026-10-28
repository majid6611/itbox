package api

import (
	"os"
	"path/filepath"
	"testing"
)

func writeMsg(t *testing.T, dir, base, id, callerID, origtime string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	txt := "[message]\norigmailbox=101\ncallerid=" + callerID + "\norigtime=" + origtime + "\nmsg_id=" + id + "\nduration=7\n"
	os.WriteFile(filepath.Join(dir, base+".txt"), []byte(txt), 0o644)
	os.WriteFile(filepath.Join(dir, base+".wav"), []byte("RIFF"+id), 0o644)
}

func TestMailboxMessagesAndDelete(t *testing.T) {
	spool := t.TempDir()
	inbox := filepath.Join(spool, "101", "INBOX")
	writeMsg(t, inbox, "msg0000", "1000-0001", `"Bob" <102>`, "1000")
	writeMsg(t, inbox, "msg0001", "2000-0002", `"unknown" <>`, "2000")
	writeMsg(t, inbox, "msg0002", "3000-0003", `"Carol" <103>`, "3000")
	writeMsg(t, filepath.Join(spool, "101", "Old"), "msg0000", "500-0009", `"Dan" <104>`, "500")
	// A message still being recorded: audio but no info file yet.
	os.WriteFile(filepath.Join(inbox, "msg0003.wav"), []byte("x"), 0o644)
	// Another mailbox, never visible through 101.
	writeMsg(t, filepath.Join(spool, "102", "INBOX"), "msg0000", "9999-0001", `"Eve" <105>`, "9999")

	msgs := mailboxMessages(spool, "101", map[string]bool{"3000-0003": true})
	if len(msgs) != 4 {
		t.Fatalf("want 4 messages, got %d", len(msgs))
	}
	// Newest first.
	if msgs[0].ID != "3000-0003" || msgs[3].ID != "500-0009" {
		t.Errorf("wrong order: %+v", msgs)
	}
	if msgs[0].New {
		t.Error("a message already played in the portal is not new")
	}
	if !msgs[1].New || msgs[3].New {
		t.Error("INBOX messages are new, Old ones are not")
	}
	if msgs[0].From != "Carol (103)" || msgs[1].From != "Unknown caller" || msgs[0].Seconds != 7 {
		t.Errorf("bad parse: %+v", msgs[:2])
	}

	// Delete the middle INBOX message: the one after it moves down so the
	// numbering has no gap.
	var middle spoolMessage
	for _, m := range msgs {
		if m.ID == "2000-0002" {
			middle = m
		}
	}
	if err := deleteMessage(middle); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"msg0000.txt", "msg0000.wav", "msg0001.txt", "msg0001.wav"} {
		if _, err := os.Stat(filepath.Join(inbox, want)); err != nil {
			t.Errorf("expected %s after delete: %v", want, err)
		}
	}
	if _, err := os.Stat(filepath.Join(inbox, "msg0002.txt")); err == nil {
		t.Error("msg0002 should have been renumbered")
	}
	after := readFolder(inbox, true)
	if len(after) != 2 || after[0].ID != "1000-0001" || after[1].ID != "3000-0003" {
		t.Errorf("after delete: %+v", after)
	}
	if string(mustRead(t, filepath.Join(inbox, "msg0001.wav"))) != "RIFF3000-0003" {
		t.Error("audio did not follow its message when renumbered")
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCallsInvolvingAndNames(t *testing.T) {
	calls := []Call{
		{From: "102", To: "101", src: "102", dst: "101", Result: "missed"},
		{From: "101", To: "103", src: "101", dst: "103"},
		{From: "103", To: "104", src: "103", dst: "104"},
	}
	nameExtensions(calls, map[string]string{"101": "Alice", "102": "Bob", "103": "Carol"})
	if calls[0].From != "Bob (102)" || calls[0].To != "Alice (101)" || calls[2].To != "104" {
		t.Errorf("names: %+v", calls)
	}
	mine := callsInvolving(calls, "101")
	if len(mine) != 2 || mine[0].Direction != "in" || mine[1].Direction != "out" {
		t.Errorf("mine: %+v", mine)
	}
}
