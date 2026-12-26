package app

// The bridge opens one websocket per transcribed call and sends each person's
// audio separately (JSON events "start", "media", "ping").

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/coder/websocket"
)

var (
	idPattern       = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
	linkedRoomShape = regexp.MustCompile(`^[0-9a-f]{16}$`) // the rooms chat makes up
)

func (a *App) CaptureHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /capture", a.capture)
	mux.HandleFunc("POST /speaker", a.speaker)
	return mux
}

func (a *App) speaker(w http.ResponseWriter, r *http.Request) {
	if !a.From(r, "prosody") {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var s struct {
		MeetingID  string `json:"meeting_id"`
		Room       string `json:"room"`
		EndpointID string `json:"endpoint_id"`
		Name       string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&s); err != nil ||
		!idPattern.MatchString(s.MeetingID) || !idPattern.MatchString(s.EndpointID) || s.Name == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if _, err := a.DB.Exec(r.Context(), `
		INSERT INTO transcript_speakers (meeting_id, endpoint_id, name, room) VALUES ($1, $2, left($3, 100), $4)
		ON CONFLICT (meeting_id, endpoint_id) DO UPDATE SET name = EXCLUDED.name, room = EXCLUDED.room, seen_at = now()
	`, s.MeetingID, s.EndpointID, s.Name, s.Room); err != nil {
		log.Printf("speaker: %v", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type event struct {
	Event string          `json:"event"`
	ID    json.RawMessage `json:"id"`
	Start struct {
		Tag              string `json:"tag"`
		CustomParameters struct {
			EndpointID string `json:"endpointId"`
		} `json:"customParameters"`
	} `json:"start"`
	Media struct {
		Tag       string `json:"tag"`
		Timestamp string `json:"timestamp"`
		Payload   string `json:"payload"`
	} `json:"media"`
}

type stream struct {
	endpoint string
	file     *os.File
}

func (a *App) capture(w http.ResponseWriter, r *http.Request) {
	if !a.From(r, "jvb") {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	meeting := r.URL.Query().Get("sessionId")
	if !idPattern.MatchString(meeting) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 20)

	started := time.Now()
	var id int64
	if err := a.DB.QueryRow(r.Context(), `INSERT INTO transcripts (meeting_id) VALUES ($1) RETURNING id`, meeting).Scan(&id); err != nil {
		log.Printf("capture: %v", err)
		return
	}
	streams := map[string]*stream{}
	defer func() {
		for _, s := range streams {
			if s.file != nil {
				s.file.Close()
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := a.finish(ctx, id); err != nil {
			log.Printf("finish transcript %d: %v", id, err)
		}
	}()

	for {
		// The bridge pings every 10 seconds; a minute of nothing means it is gone.
		ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
		_, raw, err := c.Read(ctx)
		cancel()
		if err != nil {
			return
		}
		var e event
		if json.Unmarshal(raw, &e) != nil {
			continue
		}
		switch e.Event {
		case "ping":
			pong, _ := json.Marshal(map[string]any{"event": "pong", "id": e.ID})
			if c.Write(r.Context(), websocket.MessageText, pong) != nil {
				return
			}
		case "start":
			if idPattern.MatchString(e.Start.CustomParameters.EndpointID) {
				streams[e.Start.Tag] = &stream{endpoint: e.Start.CustomParameters.EndpointID}
			}
		case "media":
			s := streams[e.Media.Tag]
			if s == nil {
				continue
			}
			if s.file == nil {
				// The name records when this person's audio began, so that the
				// streams can be put in order afterwards.
				name := fmt.Sprintf("%s_%d_%d.jsonl", s.endpoint, time.Since(started).Milliseconds(), len(streams))
				if err := os.MkdirAll(a.dir(id), 0o700); err == nil {
					s.file, err = os.OpenFile(filepath.Join(a.dir(id), name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
				}
				if s.file == nil {
					log.Printf("capture %d: can't write audio: %v", id, err)
					return
				}
			}
			line, _ := json.Marshal(map[string]string{"timestamp": e.Media.Timestamp, "payload": e.Media.Payload})
			if _, err := s.file.Write(append(line, '\n')); err != nil {
				log.Printf("capture %d: %v", id, err)
				return
			}
		}
	}
}

// finish closes a recording: it decides who may read it and queues it.
func (a *App) finish(ctx context.Context, id int64) error {
	if files, _ := filepath.Glob(filepath.Join(a.dir(id), "*.jsonl")); len(files) == 0 {
		_, err := a.DB.Exec(ctx, `DELETE FROM transcripts WHERE id = $1`, id)
		return err
	}
	var room string
	_ = a.DB.QueryRow(ctx, `
		SELECT s.room FROM transcript_speakers s JOIN transcripts t ON t.meeting_id = s.meeting_id
		WHERE t.id = $1 ORDER BY s.seen_at LIMIT 1`, id).Scan(&room)
	if linkedRoomShape.MatchString(room) && a.hasTable(ctx, "chat_messages") {
		// The first time the link was posted is the conversation it was made in.
		if _, err := a.DB.Exec(ctx, `
			UPDATE transcripts t SET group_name = m.group_name, custom_group_id = m.custom_group_id, started_by = m.sender_username,
				dm_a = CASE WHEN m.recipient_username IS NOT NULL THEN m.sender_username END, dm_b = m.recipient_username
			FROM (SELECT * FROM chat_messages WHERE content ~ ('^https?://[^[:space:]]+/' || $2 || '$') ORDER BY id LIMIT 1) m
			WHERE t.id = $1`, id, room); err != nil {
			return err
		}
	}
	_, err := a.DB.Exec(ctx, `UPDATE transcripts SET status = 'queued', ended_at = now() WHERE id = $1`, id)
	return err
}

func (a *App) hasTable(ctx context.Context, name string) bool {
	var ok bool
	return a.DB.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, name).Scan(&ok) == nil && ok
}
