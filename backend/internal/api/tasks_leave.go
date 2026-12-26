package api

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// leaveTaskBoards takes a deleted user off the Tasks module's boards, so a
// new person given the same username does not inherit them. Does nothing
// when the module was never installed.
func (s *Server) leaveTaskBoards(ctx context.Context, username string) error {
	var installed bool
	if err := s.DB.QueryRow(ctx, `SELECT to_regclass('task_members') IS NOT NULL`).Scan(&installed); err != nil || !installed {
		return err
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		// The new version number tells open pages to reload.
		for _, q := range []string{
			`UPDATE task_boards SET version = version + 1 WHERE id IN (SELECT board_id FROM task_members WHERE username = $1)`,
			`UPDATE task_cards SET assignee = NULL, rev = rev + 1 WHERE assignee = $1`,
			`DELETE FROM task_members WHERE username = $1`,
		} {
			if _, err := tx.Exec(ctx, q, username); err != nil {
				return err
			}
		}
		return nil
	})
}
