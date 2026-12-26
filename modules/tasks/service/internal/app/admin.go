package app

// What the platform's administrator can do: see which boards exist and who
// runs them, give an abandoned one a new admin, or delete it. Never the cards.

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"it-platform/tasks/internal/auth"
)

func (a *App) admin(h func(*http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie("itp_session")
		if err != nil {
			answer(w, r, nil, refuse(http.StatusUnauthorized, "Sign in first."))
			return
		}
		_, err = auth.ValidateAdminSession(r.Context(), a.DB, c.Value)
		if errors.Is(err, auth.ErrInvalidSession) {
			err = refuse(http.StatusUnauthorized, "Sign in first.")
		}
		if err != nil {
			answer(w, r, nil, err)
			return
		}
		out, err := h(r)
		answer(w, r, out, err)
	}
}

type overview struct {
	ID      int64    `json:"id"`
	Name    string   `json:"name"`
	Admins  []string `json:"admins"`
	Members int      `json:"members"`
	Cards   int      `json:"cards"`
}

func (a *App) allBoards(r *http.Request) (any, error) {
	rows, err := a.DB.Query(r.Context(), `
		SELECT b.id, b.name,
			ARRAY(SELECT username FROM task_members m WHERE m.board_id = b.id AND m.is_admin ORDER BY username) AS admins,
			(SELECT count(*) FROM task_members m WHERE m.board_id = b.id) AS members,
			(SELECT count(*) FROM task_cards c WHERE c.board_id = b.id) AS cards
		FROM task_boards b ORDER BY lower(b.name), b.id`)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[overview])
	if err == nil && out == nil {
		out = []overview{}
	}
	return out, err
}

func (a *App) appointAdmin(r *http.Request) (any, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	people, err := a.people(r.Context())
	if err != nil {
		return nil, err
	}
	who := strings.ToLower(r.PathValue("user"))
	if !slices.Contains(people, who) {
		return nil, refuse(http.StatusBadRequest, "No such person in the company directory.")
	}
	return nil, a.locked(r.Context(), id, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `
			INSERT INTO task_members (board_id, username, is_admin) VALUES ($1, $2, true)
			ON CONFLICT (board_id, username) DO UPDATE SET is_admin = true`, id, who)
		return err
	})
}

func (a *App) removeBoard(r *http.Request) (any, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	return nil, a.locked(r.Context(), id, func(tx pgx.Tx) error {
		return dropBoard(r.Context(), tx, id)
	})
}
