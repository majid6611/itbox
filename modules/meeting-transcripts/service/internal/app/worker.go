package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	maxAttempts = 3
	retryAfter  = 5 * time.Minute
)

// Recover puts back what a restart interrupted.
func (a *App) Recover(ctx context.Context) {
	rows, err := a.DB.Query(ctx, `SELECT id FROM transcripts WHERE status = 'recording'`)
	if err == nil {
		ids, _ := pgx.CollectRows(rows, pgx.RowTo[int64])
		for _, id := range ids {
			if err := a.finish(ctx, id); err != nil {
				log.Printf("recover transcript %d: %v", id, err)
			}
		}
	}
	if _, err := a.DB.Exec(ctx, `UPDATE transcripts SET status = 'queued' WHERE status = 'transcribing'`); err != nil {
		log.Printf("recover: %v", err)
	}
}

// Run works through the queue, one transcript at a time, until ctx ends.
func (a *App) Run(ctx context.Context) {
	for ctx.Err() == nil {
		worked, err := a.ProcessNext(ctx)
		if err != nil && ctx.Err() == nil {
			log.Printf("transcribe: %v", err)
		}
		if worked && err == nil {
			continue
		}
		a.Tidy(ctx)
		select {
		case <-ctx.Done():
		case <-time.After(10 * time.Second):
		}
	}
}

// ProcessNext transcribes the oldest waiting recording, if there is one.
func (a *App) ProcessNext(ctx context.Context) (bool, error) {
	var id int64
	var meeting string
	err := a.DB.QueryRow(ctx, `
		UPDATE transcripts SET status = 'transcribing' WHERE id = (
			SELECT id FROM transcripts WHERE status = 'queued' AND not_before <= now() ORDER BY id LIMIT 1)
		RETURNING id, meeting_id`).Scan(&id, &meeting)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := a.transcribe(ctx, id, meeting); err != nil {
		log.Printf("transcript %d: %v", id, err)
		_, err = a.DB.Exec(ctx, `
			UPDATE transcripts SET attempts = attempts + 1, not_before = now() + make_interval(secs => $3),
				status = CASE WHEN attempts + 1 >= $2 THEN 'error' ELSE 'queued' END
			WHERE id = $1`, id, maxAttempts, retryAfter.Seconds())
		return true, err
	}
	// The text is stored; the audio has done its job.
	if err := os.RemoveAll(a.dir(id)); err != nil {
		log.Printf("transcript %d: remove audio: %v", id, err)
	}
	if err := a.tellChat(ctx, id); err != nil {
		log.Printf("transcript %d: post to chat: %v", id, err)
	}
	return true, nil
}

type segment struct {
	Start float64 `json:"start"`
	Text  string  `json:"text"`
}

func (a *App) transcribe(ctx context.Context, id int64, meeting string) error {
	files, err := filepath.Glob(filepath.Join(a.dir(id), "*.jsonl"))
	if err != nil || len(files) == 0 {
		return fmt.Errorf("no audio found: %v", err)
	}
	names := map[string]string{}
	rows, err := a.DB.Query(ctx, `SELECT endpoint_id, name FROM transcript_speakers WHERE meeting_id = $1`, meeting)
	if err != nil {
		return err
	}
	var endpoint, name string
	if _, err := pgx.ForEachRow(rows, []any{&endpoint, &name}, func() error { names[endpoint] = name; return nil }); err != nil {
		return err
	}

	var lines [][]any
	for _, file := range files {
		// <endpoint>_<milliseconds into the call>_<n>.jsonl
		parts := strings.Split(filepath.Base(file), "_")
		if len(parts) != 3 {
			continue
		}
		offset, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil {
			continue
		}
		speaker := names[parts[0]]
		if speaker == "" {
			speaker = "?"
		}
		segments, err := a.hear(ctx, file)
		if err != nil {
			return err
		}
		for _, s := range segments {
			lines = append(lines, []any{id, offset + int64(s.Start*1000), speaker, s.Text})
		}
	}

	tx, err := a.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM transcript_lines WHERE transcript_id = $1`, id); err != nil {
		return err
	}
	for _, l := range lines {
		if _, err := tx.Exec(ctx, `INSERT INTO transcript_lines (transcript_id, start_ms, speaker, content) VALUES ($1, $2, $3, $4)`, l...); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE transcripts SET status = 'done' WHERE id = $1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (a *App) hear(ctx context.Context, file string) ([]segment, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", a.Engine+"/transcribe", f)
	if err != nil {
		return nil, err
	}
	req.ContentLength = info.Size()
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("speech engine: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("speech engine answered %s", res.Status)
	}
	var out struct {
		Segments []segment `json:"segments"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<20)).Decode(&out); err != nil {
		return nil, fmt.Errorf("speech engine reply: %w", err)
	}
	return out.Segments, nil
}

// tellChat posts a link in the conversation the call started in. Chat shows
// new rows live when told on this channel.
func (a *App) tellChat(ctx context.Context, id int64) error {
	if !a.hasTable(ctx, "chat_messages") {
		return nil
	}
	var message int64
	err := a.DB.QueryRow(ctx, `
		INSERT INTO chat_messages (sender_username, group_name, custom_group_id, recipient_username, content)
		SELECT started_by, group_name, custom_group_id, dm_b, '/portal/transcripts/' || id
		FROM transcripts WHERE id = $1 AND started_by IS NOT NULL
		RETURNING id`, id).Scan(&message)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = a.DB.Exec(ctx, `SELECT pg_notify('chat_new_message', $1)`, strconv.FormatInt(message, 10))
	return err
}

// Tidy drops audio that could not be transcribed for a week, and names from
// calls nobody transcribed.
func (a *App) Tidy(ctx context.Context) {
	rows, err := a.DB.Query(ctx, `SELECT id FROM transcripts WHERE status = 'error' AND ended_at < now() - interval '7 days'`)
	if err != nil {
		return
	}
	ids, _ := pgx.CollectRows(rows, pgx.RowTo[int64])
	for _, id := range ids {
		if err := os.RemoveAll(a.dir(id)); err != nil {
			log.Printf("tidy %d: %v", id, err)
		}
	}
	if _, err := a.DB.Exec(ctx, `
		DELETE FROM transcript_speakers s WHERE seen_at < now() - interval '1 day'
		AND NOT EXISTS (SELECT FROM transcripts t WHERE t.meeting_id = s.meeting_id)`); err != nil {
		log.Printf("tidy: %v", err)
	}
}
