package app

import (
	"context"
	"net/http"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"
)

var errNoColumn = refuse(http.StatusNotFound, "That column is no longer there.")

func columnIDs(ctx context.Context, tx pgx.Tx, board int64) ([]int64, error) {
	rows, err := tx.Query(ctx, `SELECT id FROM task_columns WHERE board_id = $1 ORDER BY position, id`, board)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// number writes each row's place in ids as its position.
func number(ctx context.Context, tx pgx.Tx, table string, ids []int64) error {
	_, err := tx.Exec(ctx, `UPDATE `+table+` t SET position = x.n - 1
		FROM unnest($1::bigint[]) WITH ORDINALITY AS x(id, n) WHERE t.id = x.id`, ids)
	return err
}

// columnChange runs a board admin's edit to one of the board's columns.
func (a *App) columnChange(r *http.Request, user string, fn func(tx pgx.Tx, board, col int64, cols []int64) error) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	col, err := strconv.ParseInt(r.PathValue("col"), 10, 64)
	if err != nil {
		return errNoColumn
	}
	return a.change(r.Context(), id, user, true, func(tx pgx.Tx) error {
		cols, err := columnIDs(r.Context(), tx, id)
		if err != nil {
			return err
		}
		if !slices.Contains(cols, col) {
			return errNoColumn
		}
		return fn(tx, id, col, cols)
	})
}

func (a *App) addColumn(r *http.Request, user string) (any, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct{ Name string }
	if err := read(r, &in); err != nil {
		return nil, err
	}
	var col int64
	err = a.change(r.Context(), id, user, true, func(tx pgx.Tx) error {
		title, err := name(in.Name)
		if err != nil {
			return err
		}
		return tx.QueryRow(r.Context(), `
			INSERT INTO task_columns (board_id, name, position)
			SELECT $1, $2, count(*) FROM task_columns WHERE board_id = $1 RETURNING id`, id, title).Scan(&col)
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"id": col}, nil
}

func (a *App) renameColumn(r *http.Request, user string) (any, error) {
	var in struct{ Name string }
	if err := read(r, &in); err != nil {
		return nil, err
	}
	return nil, a.columnChange(r, user, func(tx pgx.Tx, _, col int64, _ []int64) error {
		title, err := name(in.Name)
		if err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(), `UPDATE task_columns SET name = $2 WHERE id = $1`, col, title)
		return err
	})
}

func (a *App) moveColumn(r *http.Request, user string) (any, error) {
	var in struct{ Before *int64 }
	if err := read(r, &in); err != nil {
		return nil, err
	}
	return nil, a.columnChange(r, user, func(tx pgx.Tx, _, col int64, cols []int64) error {
		return number(r.Context(), tx, "task_columns", order(cols, col, in.Before))
	})
}

// removeColumn takes ?to=, the column that gets this one's cards.
func (a *App) removeColumn(r *http.Request, user string) (any, error) {
	ctx := r.Context()
	to, _ := strconv.ParseInt(r.URL.Query().Get("to"), 10, 64)
	return nil, a.columnChange(r, user, func(tx pgx.Tx, board, col int64, cols []int64) error {
		if len(cols) == 1 {
			return refuse(http.StatusConflict, "A board needs at least one column.")
		}
		var holds bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM task_cards WHERE column_id = $1)`, col).Scan(&holds); err != nil {
			return err
		}
		if holds {
			if to == col || !slices.Contains(cols, to) {
				return refuse(http.StatusConflict, "Choose which column gets the cards in this one.")
			}
			// The arriving cards go after the ones already there, in their order.
			if _, err := tx.Exec(ctx, `
				UPDATE task_cards SET column_id = $2,
					position = position + (SELECT coalesce(max(position) + 1, 0) FROM task_cards WHERE column_id = $2)
				WHERE column_id = $1`, col, to); err != nil {
				return err
			}
			if err := renumber(ctx, tx, to); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM task_columns WHERE id = $1`, col); err != nil {
			return err
		}
		return number(ctx, tx, "task_columns", slices.DeleteFunc(cols, func(c int64) bool { return c == col }))
	})
}
