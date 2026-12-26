package app

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"it-platform/transcripts/internal/auth"
)

type transcript struct {
	ID           int64      `json:"id"`
	StartedAt    time.Time  `json:"started_at"`
	EndedAt      *time.Time `json:"ended_at,omitempty"`
	Status       string     `json:"status"`
	Kind         string     `json:"kind"` // group, private_group, direct or none
	Conversation string     `json:"conversation"`
	Speakers     []string   `json:"speakers"`
	Lines        []line     `json:"lines,omitempty"`
}

type line struct {
	StartMS int64  `json:"start_ms"`
	Speaker string `json:"speaker"`
	Text    string `json:"text"`
}

const columns = `SELECT t.id, t.started_at, t.ended_at, t.status,
	CASE WHEN group_name IS NOT NULL THEN 'group' WHEN custom_group_id IS NOT NULL THEN 'private_group'
		WHEN dm_a IS NOT NULL THEN 'direct' ELSE 'none' END,
	coalesce(group_name, dm_a || ', ' || dm_b, ''),
	ARRAY(SELECT DISTINCT name FROM transcript_speakers s WHERE s.meeting_id = t.meeting_id ORDER BY name)
	FROM transcripts t`

// The lists sit at .../list because the platform only forwards what is below a
// module's path, not the path itself.
func (a *App) APIHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/portal/transcripts/list", a.employee(a.portalList))
	mux.HandleFunc("GET /api/portal/transcripts/{id}", a.employee(a.portalGet))
	mux.HandleFunc("GET /api/transcripts/list", a.admin(a.adminList))
	mux.HandleFunc("GET /api/transcripts/{id}", a.admin(a.adminGet))
	mux.HandleFunc("DELETE /api/transcripts/{id}", a.admin(a.adminDelete))
	return mux
}

func (a *App) employee(h func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie("itp_employee_session")
		if err != nil {
			reply(w, http.StatusUnauthorized, nil)
			return
		}
		user, err := auth.ValidateEmployeeSession(r.Context(), a.DB, c.Value)
		if err != nil {
			reply(w, http.StatusUnauthorized, nil)
			return
		}
		h(w, r, user)
	}
}

func (a *App) admin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie("itp_session")
		if err != nil {
			reply(w, http.StatusUnauthorized, nil)
			return
		}
		if _, err := auth.ValidateAdminSession(r.Context(), a.DB, c.Value); err != nil {
			reply(w, http.StatusUnauthorized, nil)
			return
		}
		h(w, r)
	}
}

// readable is the condition for the transcripts an employee may see.
func (a *App) readable(ctx context.Context, user string) (string, []any, error) {
	groups, err := a.Groups(ctx, user)
	if err != nil {
		return "", nil, err
	}
	where := `(group_name = ANY($1) OR dm_a = $2 OR dm_b = $2`
	if a.hasTable(ctx, "chat_group_members") {
		where += ` OR custom_group_id IN (SELECT group_id FROM chat_group_members WHERE username = $2)`
	}
	return where + `)`, []any{groups, user}, nil
}

func (a *App) query(ctx context.Context, where string, args ...any) ([]transcript, error) {
	rows, err := a.DB.Query(ctx, columns+` WHERE `+where+` ORDER BY t.id DESC LIMIT 200`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []transcript{}
	for rows.Next() {
		var t transcript
		if err := rows.Scan(&t.ID, &t.StartedAt, &t.EndedAt, &t.Status, &t.Kind, &t.Conversation, &t.Speakers); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (a *App) lines(ctx context.Context, id int64) ([]line, error) {
	rows, err := a.DB.Query(ctx, `SELECT start_ms, speaker, content FROM transcript_lines WHERE transcript_id = $1 ORDER BY start_ms, id`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (line, error) {
		var l line
		return l, r.Scan(&l.StartMS, &l.Speaker, &l.Text)
	})
}

func (a *App) portalList(w http.ResponseWriter, r *http.Request, user string) {
	where, args, err := a.readable(r.Context(), user)
	if err != nil {
		fail(w, err)
		return
	}
	a.list(w, r, where, args...)
}

func (a *App) adminList(w http.ResponseWriter, r *http.Request) { a.list(w, r, "true") }

func (a *App) list(w http.ResponseWriter, r *http.Request, where string, args ...any) {
	found, err := a.query(r.Context(), where, args...)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{"transcripts": found})
}

// one answers with a transcript matching where; anything else is "not found",
// so an outsider can't tell a hidden transcript from a missing one.
func (a *App) one(w http.ResponseWriter, r *http.Request, where string, args []any, withText func(transcript) bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		reply(w, http.StatusNotFound, nil)
		return
	}
	found, err := a.query(r.Context(), where+` AND t.id = $`+strconv.Itoa(len(args)+1), append(args, id)...)
	if err != nil {
		fail(w, err)
		return
	}
	if len(found) == 0 {
		reply(w, http.StatusNotFound, nil)
		return
	}
	t := found[0]
	if withText(t) {
		if t.Lines, err = a.lines(r.Context(), id); err != nil {
			fail(w, err)
			return
		}
	}
	reply(w, http.StatusOK, t)
}

func (a *App) portalGet(w http.ResponseWriter, r *http.Request, user string) {
	where, args, err := a.readable(r.Context(), user)
	if err != nil {
		fail(w, err)
		return
	}
	a.one(w, r, where, args, func(transcript) bool { return true })
}

// The admin reads only calls that belong to no conversation.
func (a *App) adminGet(w http.ResponseWriter, r *http.Request) {
	a.one(w, r, "true", nil, func(t transcript) bool { return t.Kind == "none" })
}

func (a *App) adminDelete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		reply(w, http.StatusNotFound, nil)
		return
	}
	tag, err := a.DB.Exec(r.Context(), `DELETE FROM transcripts WHERE id = $1 AND status <> 'recording'`, id)
	if err != nil {
		fail(w, err)
		return
	}
	if tag.RowsAffected() == 0 {
		reply(w, http.StatusNotFound, nil)
		return
	}
	if err := os.RemoveAll(a.dir(id)); err != nil {
		log.Printf("delete %d: remove audio: %v", id, err)
	}
	w.WriteHeader(http.StatusNoContent)
}

func fail(w http.ResponseWriter, err error) {
	if !errors.Is(err, context.Canceled) {
		log.Printf("api: %v", err)
	}
	reply(w, http.StatusInternalServerError, nil)
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if body != nil {
		json.NewEncoder(w).Encode(body)
	}
}
