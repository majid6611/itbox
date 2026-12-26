package api

import (
	"context"
	"testing"

	"it-platform/backend/internal/testdb"
)

func TestDeletingUserLeavesTaskBoards(t *testing.T) {
	ctx := context.Background()
	s := &Server{DB: testdb.New(t)}
	if err := s.leaveTaskBoards(ctx, "ann"); err != nil {
		t.Fatalf("without the module: %v", err)
	}
	if _, err := s.DB.Exec(ctx, `
		CREATE TABLE task_boards (id int, version int);
		CREATE TABLE task_members (board_id int, username text);
		CREATE TABLE task_cards (board_id int, assignee text, rev int);
		INSERT INTO task_boards VALUES (1, 1), (2, 1);
		INSERT INTO task_members VALUES (1, 'ann'), (1, 'ben'), (2, 'ben');
		INSERT INTO task_cards VALUES (1, 'ann', 1), (2, 'ben', 1)`); err != nil {
		t.Fatal(err)
	}
	if err := s.leaveTaskBoards(ctx, "ann"); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := s.DB.QueryRow(ctx, `SELECT concat_ws(' ',
		(SELECT string_agg(username, ',' ORDER BY board_id) FROM task_members),
		(SELECT string_agg(coalesce(assignee, '-') || rev, ',' ORDER BY board_id) FROM task_cards),
		(SELECT string_agg(version::text, ',' ORDER BY id) FROM task_boards))`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "ben,ben -2,ben1 2,1" {
		t.Fatal(got)
	}
}
