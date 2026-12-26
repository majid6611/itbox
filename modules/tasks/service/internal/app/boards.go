package app

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

type summary struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Admin bool   `json:"admin"`
}

func (a *App) listBoards(r *http.Request, user string) (any, error) {
	rows, err := a.DB.Query(r.Context(), `
		SELECT b.id, b.name, m.is_admin AS admin FROM task_boards b
		JOIN task_members m ON m.board_id = b.id AND m.username = $1
		ORDER BY lower(b.name), b.id`, user)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[summary])
	if err == nil && out == nil {
		out = []summary{}
	}
	return out, err
}

func (a *App) createBoard(r *http.Request, user string) (any, error) {
	var in struct {
		Name    string   `json:"name"`
		Columns []string `json:"columns"` // in the creator's language
	}
	if err := read(r, &in); err != nil {
		return nil, err
	}
	title, err := name(in.Name)
	if err != nil {
		return nil, err
	}
	if len(in.Columns) == 0 || len(in.Columns) > 10 {
		in.Columns = []string{"To do", "Doing", "Done"}
	}
	for i := range in.Columns {
		if in.Columns[i], err = name(in.Columns[i]); err != nil {
			return nil, err
		}
	}
	ctx := r.Context()
	var id int64
	err = pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO task_boards (name, created_by) VALUES ($1, $2) RETURNING id`, title, user).Scan(&id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO task_members (board_id, username, is_admin) VALUES ($1, $2, true)`, id, user); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO task_columns (board_id, name, position)
			SELECT $1, c.name, c.n - 1 FROM unnest($2::text[]) WITH ORDINALITY AS c(name, n)`, id, in.Columns)
		return err
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"id": id}, nil
}

type member struct {
	Username string `json:"username"`
	Admin    bool   `json:"admin"`
	Disabled bool   `json:"disabled"`
}

// face is what a card shows on the board; the description is fetched when
// the card is opened.
type face struct {
	ID             int64   `json:"id"`
	Title          string  `json:"title"`
	Assignee       *string `json:"assignee"`
	Due            *string `json:"due"`
	HasDescription bool    `json:"has_description"`
	Rev            int     `json:"rev"`
}

type column struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Cards []face `json:"cards"`
}

type board struct {
	ID      int64    `json:"id"`
	Name    string   `json:"name"`
	Version int64    `json:"version"`
	Admin   bool     `json:"admin"`
	Members []member `json:"members"`
	Columns []column `json:"columns"`
}

func (a *App) getBoard(r *http.Request, user string) (any, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	admin, err := role(ctx, a.DB, id, user)
	if err != nil {
		return nil, err
	}
	b := board{ID: id, Admin: admin, Columns: []column{}}
	// One snapshot, so the version matches what is sent with it.
	err = pgx.BeginTxFunc(ctx, a.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT name, version FROM task_boards WHERE id = $1`, id).Scan(&b.Name, &b.Version); err != nil {
			return err
		}
		if r.URL.Query().Get("since") == strconv.FormatInt(b.Version, 10) {
			return nil
		}
		rows, err := tx.Query(ctx, `
			SELECT username, is_admin AS admin, EXISTS (SELECT FROM disabled_users d WHERE lower(d.username) = m.username) AS disabled
			FROM task_members m WHERE board_id = $1 ORDER BY username`, id)
		if err != nil {
			return err
		}
		if b.Members, err = pgx.CollectRows(rows, pgx.RowToStructByName[member]); err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `SELECT id, name FROM task_columns WHERE board_id = $1 ORDER BY position, id`, id)
		if err != nil {
			return err
		}
		at := map[int64]int{}
		var cid int64
		var cname string
		if _, err := pgx.ForEachRow(rows, []any{&cid, &cname}, func() error {
			at[cid] = len(b.Columns)
			b.Columns = append(b.Columns, column{ID: cid, Name: cname, Cards: []face{}})
			return nil
		}); err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `
			SELECT column_id, id, title, assignee, to_char(due, 'YYYY-MM-DD'), description <> '', rev
			FROM task_cards WHERE board_id = $1 AND archived_at IS NULL ORDER BY position, id`, id)
		if err != nil {
			return err
		}
		var c face
		_, err = pgx.ForEachRow(rows, []any{&cid, &c.ID, &c.Title, &c.Assignee, &c.Due, &c.HasDescription, &c.Rev}, func() error {
			i := at[cid]
			b.Columns[i].Cards = append(b.Columns[i].Cards, c)
			return nil
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	if b.Members == nil {
		return nil, nil // unchanged since the version the page has
	}
	return b, nil
}

func (a *App) renameBoard(r *http.Request, user string) (any, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct{ Name string }
	if err := read(r, &in); err != nil {
		return nil, err
	}
	return nil, a.change(r.Context(), id, user, true, func(tx pgx.Tx) error {
		title, err := name(in.Name)
		if err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(), `UPDATE task_boards SET name = $2 WHERE id = $1`, id, title)
		return err
	})
}

func (a *App) deleteBoard(r *http.Request, user string) (any, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	return nil, a.change(r.Context(), id, user, true, func(tx pgx.Tx) error {
		return dropBoard(r.Context(), tx, id)
	})
}

// dropBoard removes cards first: they hold on to their columns.
func dropBoard(ctx context.Context, tx pgx.Tx, id int64) error {
	if _, err := tx.Exec(ctx, `DELETE FROM task_cards WHERE board_id = $1`, id); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM task_boards WHERE id = $1`, id)
	return err
}

// keepsAnAdmin refuses a change that would leave nobody running the board.
func keepsAnAdmin(ctx context.Context, tx pgx.Tx, id int64) error {
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM task_members WHERE board_id = $1 AND is_admin)`, id).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return refuse(http.StatusConflict, "A board needs at least one admin. Make someone else an admin first.")
	}
	return nil
}

func (a *App) putMember(r *http.Request, user string) (any, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct{ Admin bool }
	if err := read(r, &in); err != nil {
		return nil, err
	}
	who := strings.ToLower(r.PathValue("user"))
	ctx := r.Context()
	// Only someone running this board learns anything from the directory.
	admin, err := role(ctx, a.DB, id, user)
	if err != nil {
		return nil, err
	}
	var known []string
	if admin {
		var onBoard bool
		if err := a.DB.QueryRow(ctx, `SELECT EXISTS (SELECT FROM task_members WHERE board_id = $1 AND username = $2)`, id, who).Scan(&onBoard); err != nil {
			return nil, err
		}
		if onBoard {
			known = []string{who} // changing a role needs no directory
		} else if known, err = a.people(ctx); err != nil {
			return nil, err
		}
	}
	return nil, a.change(ctx, id, user, true, func(tx pgx.Tx) error {
		if !slices.Contains(known, who) {
			return refuse(http.StatusBadRequest, "No such person in the company directory.")
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO task_members (board_id, username, is_admin) VALUES ($1, $2, $3)
			ON CONFLICT (board_id, username) DO UPDATE SET is_admin = excluded.is_admin`, id, who, in.Admin); err != nil {
			return err
		}
		return keepsAnAdmin(ctx, tx, id)
	})
}

func (a *App) removeMember(r *http.Request, user string) (any, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	who := strings.ToLower(r.PathValue("user"))
	ctx := r.Context()
	return nil, a.change(ctx, id, user, true, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM task_members WHERE board_id = $1 AND username = $2`, id, who); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE task_cards SET assignee = NULL, rev = rev + 1 WHERE board_id = $1 AND assignee = $2`, id, who); err != nil {
			return err
		}
		return keepsAnAdmin(ctx, tx, id)
	})
}
