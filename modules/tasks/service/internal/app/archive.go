package app

import (
	"net/http"

	"github.com/jackc/pgx/v5"
)

func (a *App) archiveCard(r *http.Request, user string) (any, error) {
	ctx := r.Context()
	return nil, a.cardChange(r, user, false, func(tx pgx.Tx, c card) error {
		if c.Archived {
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE task_cards SET archived_at = now() WHERE id = $1`, c.ID); err != nil {
			return err
		}
		return renumber(ctx, tx, c.ColumnID)
	})
}

// restoreCard puts it back at the bottom of its column.
func (a *App) restoreCard(r *http.Request, user string) (any, error) {
	ctx := r.Context()
	return nil, a.cardChange(r, user, false, func(tx pgx.Tx, c card) error {
		if !c.Archived {
			return nil
		}
		_, err := tx.Exec(ctx, `
			UPDATE task_cards SET archived_at = NULL,
				position = (SELECT coalesce(max(position) + 1, 0) FROM task_cards WHERE column_id = $2 AND archived_at IS NULL)
			WHERE id = $1`, c.ID, c.ColumnID)
		return err
	})
}

// deleteCard is for good, so it takes a board admin and an archived card.
func (a *App) deleteCard(r *http.Request, user string) (any, error) {
	return nil, a.cardChange(r, user, true, func(tx pgx.Tx, c card) error {
		if !c.Archived {
			return refuse(http.StatusConflict, "Archive the card before deleting it for good.")
		}
		_, err := tx.Exec(r.Context(), `DELETE FROM task_cards WHERE id = $1`, c.ID)
		return err
	})
}

type archivedCard struct {
	ID     int64  `json:"id"`
	Title  string `json:"title"`
	Column string `json:"column" db:"column_name"`
}

func (a *App) archived(r *http.Request, user string) (any, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	if _, err := role(r.Context(), a.DB, id, user); err != nil {
		return nil, err
	}
	rows, err := a.DB.Query(r.Context(), `
		SELECT c.id, c.title, col.name AS column_name FROM task_cards c JOIN task_columns col ON col.id = c.column_id
		WHERE c.board_id = $1 AND c.archived_at IS NOT NULL ORDER BY c.archived_at DESC, c.id DESC`, id)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[archivedCard])
	if err == nil && out == nil {
		out = []archivedCard{}
	}
	return out, err
}
