package app

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

var (
	errNoCard     = refuse(http.StatusNotFound, "This card no longer exists.")
	errColumnGone = refuse(http.StatusConflict, "That column is no longer there.")
)

type card struct {
	ID          int64   `json:"id"`
	BoardID     int64   `json:"board_id"`
	ColumnID    int64   `json:"column_id"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Assignee    *string `json:"assignee"`
	Due         *string `json:"due"`
	Rev         int     `json:"rev"`
	Archived    bool    `json:"archived"`
}

type querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func loadCard(ctx context.Context, q querier, id int64) (c card, err error) {
	err = q.QueryRow(ctx, `
		SELECT id, board_id, column_id, title, description, assignee, to_char(due, 'YYYY-MM-DD'), rev, archived_at IS NOT NULL
		FROM task_cards WHERE id = $1`, id).
		Scan(&c.ID, &c.BoardID, &c.ColumnID, &c.Title, &c.Description, &c.Assignee, &c.Due, &c.Rev, &c.Archived)
	if errors.Is(err, pgx.ErrNoRows) {
		err = errNoCard
	}
	return c, err
}

// cardFor finds the card in the path and checks the user is on its board.
func (a *App) cardFor(r *http.Request, user string) (card, error) {
	id, err := pathID(r, "card")
	if err != nil {
		return card{}, errNoCard
	}
	c, err := loadCard(r.Context(), a.DB, id)
	if err != nil {
		return c, err
	}
	if _, err := role(r.Context(), a.DB, c.BoardID, user); err != nil {
		if errors.Is(err, errNoBoard) {
			err = errNoCard
		}
		return c, err
	}
	return c, nil
}

// cardChange runs an edit to a card as it stands once the board is held.
func (a *App) cardChange(r *http.Request, user string, needAdmin bool, fn func(tx pgx.Tx, c card) error) error {
	found, err := a.cardFor(r, user)
	if err != nil {
		return err
	}
	return a.change(r.Context(), found.BoardID, user, needAdmin, func(tx pgx.Tx) error {
		c, err := loadCard(r.Context(), tx, found.ID)
		if err != nil {
			return err
		}
		return fn(tx, c)
	})
}

// cardIDs is a column's cards in order, archived ones left out.
func cardIDs(ctx context.Context, tx pgx.Tx, col int64) ([]int64, error) {
	rows, err := tx.Query(ctx, `SELECT id FROM task_cards WHERE column_id = $1 AND archived_at IS NULL ORDER BY position, id`, col)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

func renumber(ctx context.Context, tx pgx.Tx, col int64) error {
	ids, err := cardIDs(ctx, tx, col)
	if err != nil {
		return err
	}
	return number(ctx, tx, "task_cards", ids)
}

func onBoardColumn(ctx context.Context, tx pgx.Tx, board, col int64) error {
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM task_columns WHERE id = $1 AND board_id = $2)`, col, board).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return errColumnGone
	}
	return nil
}

func title(s string) (string, error) {
	s = strings.TrimSpace(s)
	if n := utf8.RuneCountInString(s); n == 0 || n > 200 {
		return "", refuse(http.StatusBadRequest, "A title needs 1 to 200 characters.")
	}
	return s, nil
}

func (a *App) addCard(r *http.Request, user string) (any, error) {
	board, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		ColumnID int64 `json:"column_id"`
		Title    string
	}
	if err := read(r, &in); err != nil {
		return nil, err
	}
	var id int64
	ctx := r.Context()
	err = a.change(ctx, board, user, false, func(tx pgx.Tx) error {
		t, err := title(in.Title)
		if err != nil {
			return err
		}
		if err := onBoardColumn(ctx, tx, board, in.ColumnID); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `
			INSERT INTO task_cards (board_id, column_id, title, position, created_by)
			SELECT $1, $2, $3, coalesce(max(position) + 1, 0), $4 FROM task_cards WHERE column_id = $2 AND archived_at IS NULL
			RETURNING id`, board, in.ColumnID, t, user).Scan(&id)
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"id": id}, nil
}

func (a *App) getCard(r *http.Request, user string) (any, error) {
	c, err := a.cardFor(r, user)
	if err != nil {
		return nil, err
	}
	return c, nil
}

func (a *App) saveCard(r *http.Request, user string) (any, error) {
	var in struct {
		Rev         int
		Title       string
		Description string
		Assignee    *string
		Due         *string
	}
	if err := read(r, &in); err != nil {
		return nil, err
	}
	ctx := r.Context()
	var saved card
	err := a.cardChange(r, user, false, func(tx pgx.Tx, c card) error {
		if c.Rev != in.Rev {
			return &refusal{status: http.StatusConflict, detail: "Someone else changed this card. Here is their version.",
				extra: map[string]any{"card": c}}
		}
		if c.Archived {
			return refuse(http.StatusConflict, "This card is archived. Restore it to change it.")
		}
		t, err := title(in.Title)
		if err != nil {
			return err
		}
		if utf8.RuneCountInString(in.Description) > 5000 {
			return refuse(http.StatusBadRequest, "A description can be at most 5,000 characters.")
		}
		if in.Assignee != nil && *in.Assignee == "" {
			in.Assignee = nil
		}
		if in.Assignee != nil {
			if _, err := role(ctx, tx, c.BoardID, *in.Assignee); errors.Is(err, errNoBoard) {
				return refuse(http.StatusBadRequest, "Only someone on this board can be assigned.")
			} else if err != nil {
				return err
			}
		}
		if in.Due != nil && *in.Due == "" {
			in.Due = nil
		}
		if in.Due != nil {
			if d, err := time.Parse("2006-01-02", *in.Due); err != nil || d.Year() < 1970 || d.Year() > 9999 {
				return refuse(http.StatusBadRequest, "That due date is not a date.")
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE task_cards SET title = $2, description = $3, assignee = $4, due = $5::date, rev = rev + 1, updated_at = now()
			WHERE id = $1`, c.ID, t, in.Description, in.Assignee, in.Due); err != nil {
			return err
		}
		saved, err = loadCard(ctx, tx, c.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return saved, nil
}

// moveCard does not change the card's rev: moving it must not make someone's
// half-written edit unsavable.
func (a *App) moveCard(r *http.Request, user string) (any, error) {
	var in struct {
		ColumnID int64 `json:"column_id"`
		Before   *int64
	}
	if err := read(r, &in); err != nil {
		return nil, err
	}
	ctx := r.Context()
	return nil, a.cardChange(r, user, false, func(tx pgx.Tx, c card) error {
		if c.Archived {
			return refuse(http.StatusConflict, "This card has been archived.")
		}
		if err := onBoardColumn(ctx, tx, c.BoardID, in.ColumnID); err != nil {
			return err
		}
		ids, err := cardIDs(ctx, tx, in.ColumnID)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE task_cards SET column_id = $2, updated_at = now() WHERE id = $1`, c.ID, in.ColumnID); err != nil {
			return err
		}
		if err := number(ctx, tx, "task_cards", order(ids, c.ID, in.Before)); err != nil {
			return err
		}
		if c.ColumnID != in.ColumnID {
			return renumber(ctx, tx, c.ColumnID)
		}
		return nil
	})
}
