package api

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPrivateConversations(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1
	cfg.ConnConfig.RuntimeParams["search_path"] = "pg_temp"
	ctx := t.Context()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	files, err := filepath.Glob("../dbx/migrations/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("find chat migrations: %v", err)
	}
	for _, file := range files {
		sql, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, string(sql)); err != nil {
			t.Fatal(err)
		}
	}
	s := &Server{DB: pool}
	_, err = pool.Exec(ctx, `INSERT INTO chat_messages(sender_username,recipient_username,content)
		VALUES ('alice','bob','one'), ('bob','carol','other'), ('bob','alice','two')`)
	if err != nil {
		t.Fatal(err)
	}
	msgs, err := s.fetchMessages(ctx, "alice", "", "bob", 0, 0, 0)
	if err != nil || len(msgs) != 2 || msgs[0].Content != "one" || msgs[1].Content != "two" {
		t.Fatalf("unexpected direct message history: %+v %v", msgs, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO chat_custom_groups(id,name,created_by) VALUES (1,'planning','alice');
		INSERT INTO chat_group_members(group_id,username) VALUES (1,'alice')`); err != nil {
		t.Fatal(err)
	}
	for _, user := range []string{"alice", "bob"} {
		ok, err := s.isGroupMember(ctx, 1, user)
		if err != nil || ok != (user == "alice") {
			t.Errorf("unexpected membership for %s: %v, %v", user, ok, err)
		}
	}
	if _, err := pool.Exec(ctx, "DELETE FROM chat_group_members WHERE group_id=1"); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.isGroupMember(ctx, 1, "alice"); err != nil || ok {
		t.Fatalf("membership after removal: %v, %v", ok, err)
	}
	// Unread counts cover every channel the person is in, and no other.
	if _, err := pool.Exec(ctx, `INSERT INTO chat_messages(sender_username,group_name,content)
		VALUES ('bob','partners','p'), ('bob','payroll','q'), ('bob','accounting','r')`); err != nil {
		t.Fatal(err)
	}
	sum, err := s.unreadSummary(ctx, "nadia", []string{"partners", "payroll"})
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]bool{"group:partners": true, "group:payroll": true, "group:accounting": false} {
		if (sum.Latest[key] != 0) != want {
			t.Errorf("latest[%s] = %d", key, sum.Latest[key])
		}
	}
}
