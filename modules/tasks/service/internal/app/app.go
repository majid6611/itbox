// Package app keeps the teams' task boards: who is on each, its columns and
// cards, and the order they are in.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"it-platform/tasks/internal/auth"
	"it-platform/tasks/internal/dbx"
)

type App struct {
	DB *pgxpool.Pool
	// People lists every username in the company directory.
	People func(ctx context.Context) ([]string, error)
}

// refusal is an answer a person can act on; anything else is our fault.
type refusal struct {
	status int
	detail string
	extra  map[string]any
}

// A pointer, so errors.Is can tell the fixed refusals apart.
func (r *refusal) Error() string { return r.detail }

func refuse(status int, detail string) error { return &refusal{status: status, detail: detail} }

var errNoBoard = refuse(http.StatusNotFound, "This board does not exist, or you are not on it.")

func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	const p = "/api/portal/tasks"
	emp := func(pattern string, h func(*http.Request, string) (any, error)) {
		method, path, _ := strings.Cut(pattern, " ")
		mux.HandleFunc(method+" "+p+path, a.employee(h))
	}
	emp("GET /boards", a.listBoards)
	emp("POST /boards", a.createBoard)
	emp("GET /boards/{id}", a.getBoard)
	emp("PATCH /boards/{id}", a.renameBoard)
	emp("DELETE /boards/{id}", a.deleteBoard)
	emp("PUT /boards/{id}/members/{user}", a.putMember)
	emp("DELETE /boards/{id}/members/{user}", a.removeMember)
	emp("POST /boards/{id}/columns", a.addColumn)
	emp("PATCH /boards/{id}/columns/{col}", a.renameColumn)
	emp("POST /boards/{id}/columns/{col}/move", a.moveColumn)
	emp("DELETE /boards/{id}/columns/{col}", a.removeColumn)
	emp("POST /boards/{id}/cards", a.addCard)
	emp("GET /cards/{card}", a.getCard)
	emp("PATCH /cards/{card}", a.saveCard)
	emp("POST /cards/{card}/move", a.moveCard)
	emp("POST /cards/{card}/archive", a.archiveCard)
	emp("POST /cards/{card}/restore", a.restoreCard)
	emp("DELETE /cards/{card}", a.deleteCard)
	emp("GET /boards/{id}/archived", a.archived)
	mux.HandleFunc("GET /api/tasks/boards", a.admin(a.allBoards))
	mux.HandleFunc("PUT /api/tasks/boards/{id}/admins/{user}", a.admin(a.appointAdmin))
	mux.HandleFunc("DELETE /api/tasks/boards/{id}", a.admin(a.removeBoard))
	mux.HandleFunc("GET /api/tasks/people", a.admin(func(r *http.Request) (any, error) { return a.people(r.Context()) }))
	emp("GET /people", func(r *http.Request, _ string) (any, error) { return a.people(r.Context()) })
	return mux
}

func (a *App) employee(h func(*http.Request, string) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie("itp_employee_session")
		if err != nil {
			answer(w, r, nil, refuse(http.StatusUnauthorized, "Sign in first."))
			return
		}
		user, err := auth.ValidateEmployeeSession(r.Context(), a.DB, c.Value)
		if errors.Is(err, auth.ErrInvalidSession) {
			err = refuse(http.StatusUnauthorized, "Sign in first.")
		}
		if err != nil {
			answer(w, r, nil, err)
			return
		}
		// A form on another page of this site can send a request with this
		// person's cookie, but not one marked as JSON.
		if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch {
			if kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); kind != "application/json" {
				answer(w, r, nil, refuse(http.StatusUnsupportedMediaType, "That request could not be read."))
				return
			}
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		out, err := h(r, user)
		answer(w, r, out, err)
	}
}

// answer writes a handler's result: nil means "done, nothing to say".
func answer(w http.ResponseWriter, r *http.Request, out any, err error) {
	w.Header().Set("Cache-Control", "no-store")
	status := http.StatusOK
	if err != nil {
		var no *refusal
		if !errors.As(err, &no) {
			dbx.SystemLog("error", "%s %s: %v", r.Method, r.URL.Path, err)
			no = &refusal{status: http.StatusInternalServerError, detail: "Something went wrong."}
		}
		body := map[string]any{"detail": no.detail}
		for k, v := range no.extra {
			body[k] = v
		}
		status, out = no.status, body
	}
	if out == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(out)
}

func read(r *http.Request, into any) error {
	if err := json.NewDecoder(r.Body).Decode(into); err != nil {
		return refuse(http.StatusBadRequest, "That request could not be read.")
	}
	return nil
}

func pathID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		return 0, errNoBoard
	}
	return id, nil
}

// name checks a board or column name.
func name(s string) (string, error) {
	s = strings.TrimSpace(s)
	if n := utf8.RuneCountInString(s); n == 0 || n > 60 {
		return "", refuse(http.StatusBadRequest, "A name needs 1 to 60 characters.")
	}
	return s, nil
}

// role says whether the user may see the board and whether they run it.
func role(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, board int64, user string) (admin bool, err error) {
	err = q.QueryRow(ctx, `SELECT is_admin FROM task_members WHERE board_id = $1 AND username = $2`, board, user).Scan(&admin)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, errNoBoard
	}
	return admin, err
}

// change is how every edit to a board happens: one at a time per board, only
// by someone on it, and leaving a new version number behind so other people's
// pages notice.
func (a *App) change(ctx context.Context, board int64, user string, needAdmin bool, fn func(pgx.Tx) error) error {
	return a.locked(ctx, board, func(tx pgx.Tx) error {
		admin, err := role(ctx, tx, board, user)
		if err != nil {
			return err
		}
		if needAdmin && !admin {
			return refuse(http.StatusForbidden, "Only a board admin can do that.")
		}
		return fn(tx)
	})
}

// locked runs fn holding the board's row, and bumps its version.
func (a *App) locked(ctx context.Context, board int64, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
		var found int64
		err := tx.QueryRow(ctx, `SELECT id FROM task_boards WHERE id = $1 FOR UPDATE`, board).Scan(&found)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoBoard
		}
		if err != nil {
			return err
		}
		if err := fn(tx); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE task_boards SET version = version + 1 WHERE id = $1`, board)
		return err
	})
}

// people is who can be put on a board: everyone in the directory who can
// still sign in.
func (a *App) people(ctx context.Context) ([]string, error) {
	all, err := a.People(ctx)
	if err != nil || all == nil {
		dbx.SystemLog("warn", "Company directory unavailable: %v", err)
		return nil, refuse(http.StatusServiceUnavailable, "The company directory is not available. Try again shortly.")
	}
	rows, err := a.DB.Query(ctx, `SELECT lower(username) FROM disabled_users`)
	if err != nil {
		return nil, err
	}
	disabled, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(slices.Clone(all), func(u string) bool { return slices.Contains(disabled, u) }), nil
}
