package api

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"
)

// An employee's voicemail, read straight from Asterisk's spool so it can be
// played in the portal instead of only by dialing *97. Asterisk stays the one
// that records and owns the files; this only lists, plays, and deletes them.
//
// Layout per mailbox (the extension number):
//   <spool>/<ext>/INBOX/msg0000.txt + msg0000.wav   (not yet heard on a phone)
//   <spool>/<ext>/Old/msg0000.txt   + msg0000.wav
// The .txt is a small key=value file Asterisk writes next to the audio.

type VoicemailMessage struct {
	ID      string `json:"id"`
	From    string `json:"from"`
	Date    string `json:"date"`
	Seconds int    `json:"seconds"`
	// New is true until the message has been played (here or on a phone).
	New bool `json:"new"`
}

type VoicemailListOutput struct {
	Body struct {
		Messages []VoicemailMessage `json:"messages"`
	}
}

type VoicemailIDInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	ID           string `path:"id"`
}

var (
	msgBaseRe = regexp.MustCompile(`^msg(\d{4})$`)
	// msg_id looks like 1793124950-00000003; anything else is not a message
	// we handed out, and is never used to build a path.
	msgIDRe = regexp.MustCompile(`^[0-9A-Za-z-]{1,64}$`)
)

// spoolMessage is one message found on disk.
type spoolMessage struct {
	VoicemailMessage
	dir   string // the folder it is in
	base  string // "msg0003"
	inbox bool
}

func (m spoolMessage) audioPath() string { return filepath.Join(m.dir, m.base+".wav") }

// parseMessageInfo reads the key=value lines of a msgNNNN.txt.
func parseMessageInfo(path string) map[string]string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	info := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == ';' || line[0] == '[' {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			info[k] = v
		}
	}
	return info
}

// callerFromCallerID turns `"Bob" <102>` into "Bob (102)".
func callerFromCallerID(clid string) string {
	name, num := clid, ""
	if i := strings.Index(clid, "<"); i >= 0 {
		name = clid[:i]
		num = strings.Trim(strings.TrimSpace(clid[i:]), "<>")
	}
	name = strings.Trim(strings.TrimSpace(name), `"`)
	switch {
	case name != "" && num != "" && name != num:
		return name + " (" + num + ")"
	case num != "":
		return num
	case name != "" && name != "unknown":
		return name
	}
	return "Unknown caller"
}

// readFolder lists the complete messages (both .txt and .wav present) in one
// mailbox folder, oldest first.
func readFolder(dir string, inbox bool) []spoolMessage {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []spoolMessage
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".txt") {
			continue
		}
		base := strings.TrimSuffix(name, ".txt")
		if !msgBaseRe.MatchString(base) {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, base+".wav")); err != nil {
			continue // still being recorded, or in a format we can't play
		}
		info := parseMessageInfo(filepath.Join(dir, name))
		if info == nil {
			continue
		}
		m := spoolMessage{dir: dir, base: base, inbox: inbox}
		m.ID = info["msg_id"]
		if !msgIDRe.MatchString(m.ID) {
			m.ID = "" // older Asterisk without msg_id: skip rather than guess an id
		}
		if m.ID == "" {
			continue
		}
		m.From = callerFromCallerID(info["callerid"])
		if t, err := strconv.ParseInt(info["origtime"], 10, 64); err == nil {
			m.Date = time.Unix(t, 0).UTC().Format(time.RFC3339)
		}
		m.Seconds, _ = strconv.Atoi(info["duration"])
		m.New = inbox
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].base < out[j].base })
	return out
}

// mailboxMessages is every message in a mailbox, newest first. heard is the
// set of message ids already played from the portal.
func mailboxMessages(spool, ext string, heard map[string]bool) []spoolMessage {
	msgs := append(readFolder(filepath.Join(spool, ext, "INBOX"), true), readFolder(filepath.Join(spool, ext, "Old"), false)...)
	for i := range msgs {
		if heard[msgs[i].ID] {
			msgs[i].New = false
		}
	}
	sort.SliceStable(msgs, func(i, j int) bool { return msgs[i].Date > msgs[j].Date })
	return msgs
}

// deleteMessage removes a message's files and closes the gap in the folder's
// numbering, the way Asterisk itself does — it expects msg0000, msg0001, ...
// with nothing missing in between.
func deleteMessage(m spoolMessage) error {
	files, err := filepath.Glob(filepath.Join(m.dir, m.base+".*"))
	if err != nil {
		return err
	}
	for _, f := range files {
		if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	n, _ := strconv.Atoi(msgBaseRe.FindStringSubmatch(m.base)[1])
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		return err
	}
	type renameJob struct{ from, to string }
	var jobs []renameJob
	var later []int
	seen := map[int]bool{}
	for _, e := range entries {
		stem := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
		sm := msgBaseRe.FindStringSubmatch(stem)
		if sm == nil {
			continue
		}
		i, _ := strconv.Atoi(sm[1])
		if i > n && !seen[i] {
			seen[i] = true
			later = append(later, i)
		}
	}
	sort.Ints(later)
	for _, i := range later {
		old := fmt.Sprintf("msg%04d", i)
		fresh := fmt.Sprintf("msg%04d", i-1)
		matches, _ := filepath.Glob(filepath.Join(m.dir, old+".*"))
		for _, f := range matches {
			jobs = append(jobs, renameJob{f, filepath.Join(m.dir, fresh+filepath.Ext(f))})
		}
		// Lowest first, so each target name is free by the time it's used.
		for _, j := range jobs {
			if err := os.Rename(j.from, j.to); err != nil {
				return err
			}
		}
		jobs = jobs[:0]
	}
	return nil
}

func (s *Server) myExtension(ctx context.Context, username string) (string, bool) {
	var ext string
	if err := s.DB.QueryRow(ctx, `SELECT number FROM voip_extensions WHERE username = $1`, username).Scan(&ext); err != nil {
		return "", false
	}
	return ext, true
}

func (s *Server) heardSet(ctx context.Context, ext string) map[string]bool {
	heard := map[string]bool{}
	rows, err := s.DB.Query(ctx, `SELECT msg_id FROM voip_voicemail_heard WHERE extension = $1`, ext)
	if err != nil {
		return heard
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			heard[id] = true
		}
	}
	return heard
}

// findMessage looks a message up by its id inside the caller's own mailbox
// only — the id never becomes a path, so one person can't reach another's.
func (s *Server) findMessage(ctx context.Context, ext, id string) (spoolMessage, bool) {
	if !msgIDRe.MatchString(id) {
		return spoolMessage{}, false
	}
	for _, m := range mailboxMessages(s.SpoolDir, ext, nil) {
		if m.ID == id {
			return m, true
		}
	}
	return spoolMessage{}, false
}

func registerVoicemail(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "portal-voip-voicemail",
		Method:      "GET",
		Path:        "/api/portal/voip/voicemail",
		Summary:     "The employee's own voicemail messages, newest first",
	}, func(ctx context.Context, in *PortalInput) (*VoicemailListOutput, error) {
		username, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		out := &VoicemailListOutput{}
		out.Body.Messages = []VoicemailMessage{}
		ext, ok := s.myExtension(ctx, username)
		if !ok {
			return out, nil
		}
		for _, m := range mailboxMessages(s.SpoolDir, ext, s.heardSet(ctx, ext)) {
			out.Body.Messages = append(out.Body.Messages, m.VoicemailMessage)
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "portal-voip-voicemail-heard",
		Method:      "POST",
		Path:        "/api/portal/voip/voicemail/{id}/heard",
		Summary:     "Mark a voicemail message as played",
	}, func(ctx context.Context, in *VoicemailIDInput) (*ActionOutput, error) {
		username, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		ext, ok := s.myExtension(ctx, username)
		if !ok {
			return nil, huma.Error404NotFound("no such message")
		}
		m, found := s.findMessage(ctx, ext, in.ID)
		if !found {
			return nil, huma.Error404NotFound("no such message")
		}
		if _, err := s.DB.Exec(ctx, `INSERT INTO voip_voicemail_heard (extension, msg_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, ext, m.ID); err != nil {
			return nil, internalError("mark heard", err)
		}
		out := &ActionOutput{}
		out.Body.Success = true
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "portal-voip-voicemail-delete",
		Method:      "DELETE",
		Path:        "/api/portal/voip/voicemail/{id}",
		Summary:     "Delete a voicemail message",
	}, func(ctx context.Context, in *VoicemailIDInput) (*ActionOutput, error) {
		username, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		ext, ok := s.myExtension(ctx, username)
		if !ok {
			return nil, huma.Error404NotFound("no such message")
		}
		m, found := s.findMessage(ctx, ext, in.ID)
		if !found {
			return nil, huma.Error404NotFound("no such message")
		}
		if err := deleteMessage(m); err != nil {
			return nil, internalError("delete voicemail", err)
		}
		_, _ = s.DB.Exec(ctx, `DELETE FROM voip_voicemail_heard WHERE extension = $1 AND msg_id = $2`, ext, m.ID)
		out := &ActionOutput{}
		out.Body.Success = true
		return out, nil
	})
}

// handleVoicemailAudio streams one message's audio to its owner.
func (s *Server) handleVoicemailAudio(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie("itp_employee_session")
	if err != nil {
		http.Error(w, "not authenticated", http.StatusUnauthorized)
		return
	}
	username, err := s.requireEmployeeAuth(r.Context(), cookie.Value)
	if err != nil {
		http.Error(w, "not authenticated", http.StatusUnauthorized)
		return
	}
	ext, ok := s.myExtension(r.Context(), username)
	if !ok {
		http.NotFound(w, r)
		return
	}
	m, found := s.findMessage(r.Context(), ext, chi.URLParam(r, "id"))
	if !found {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(m.audioPath())
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	http.ServeContent(w, r, "", info.ModTime(), f)
}
