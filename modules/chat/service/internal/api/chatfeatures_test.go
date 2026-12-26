package api

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// testServer opens a throwaway schema (pg_temp) with every chat migration.
func testServer(t *testing.T) (*Server, *pgxpool.Pool) {
	t.Helper()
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
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	files, _ := filepath.Glob("../dbx/migrations/*.sql")
	for _, f := range files {
		sql, _ := os.ReadFile(f)
		if _, err := pool.Exec(t.Context(), string(sql)); err != nil {
			t.Fatal(f, err)
		}
	}
	return &Server{DB: pool}, pool
}

func TestToggleReaction(t *testing.T) {
	s, pool := testServer(t)
	ctx := t.Context()
	pool.Exec(ctx, `INSERT INTO chat_messages(id,sender_username,recipient_username,content) VALUES (1,'alice','bob','hi')`)

	if err := s.toggleReaction(ctx, 1, "bob", "👍"); err != nil {
		t.Fatal(err)
	}
	if err := s.toggleReaction(ctx, 1, "alice", "👍"); err != nil {
		t.Fatal(err)
	}
	if err := s.toggleReaction(ctx, 1, "alice", "🎉"); err != nil {
		t.Fatal(err)
	}
	got, err := s.reactionsFor(ctx, []int64{1})
	if err != nil {
		t.Fatal(err)
	}
	r := got[1]
	if len(r) != 2 || r[0].Emoji != "👍" || len(r[0].Users) != 2 || r[1].Emoji != "🎉" {
		t.Fatalf("reactions = %+v", r)
	}
	// the same person again takes theirs back
	s.toggleReaction(ctx, 1, "bob", "👍")
	got, _ = s.reactionsFor(ctx, []int64{1})
	if len(got[1][0].Users) != 1 || got[1][0].Users[0] != "alice" {
		t.Fatalf("after removing: %+v", got[1])
	}
	if err := s.toggleReaction(ctx, 1, "bob", "💩"); err == nil {
		t.Error("an emoji outside the fixed set was accepted")
	}
}

func TestMuteIsPerPerson(t *testing.T) {
	s, _ := testServer(t)
	ctx := t.Context()
	if err := s.setMuted(ctx, "alice", "dm:bob", true); err != nil {
		t.Fatal(err)
	}
	if err := s.setMuted(ctx, "alice", "dm:bob", true); err != nil { // twice is fine
		t.Fatal(err)
	}
	if m, _ := s.mutedKeys(ctx, "alice"); len(m) != 1 || m[0] != "dm:bob" {
		t.Fatalf("alice muted = %v", m)
	}
	if m, _ := s.mutedKeys(ctx, "bob"); len(m) != 0 {
		t.Fatalf("bob muted = %v", m)
	}
	s.setMuted(ctx, "alice", "dm:bob", false)
	if m, _ := s.mutedKeys(ctx, "alice"); len(m) != 0 {
		t.Fatalf("after unmute = %v", m)
	}
}

func TestUnreadSummaryCountsMentionsAndLatest(t *testing.T) {
	s, pool := testServer(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO chat_messages(id,sender_username,recipient_username,content) VALUES
		(1,'bob','alice','hello'),
		(2,'bob','alice','ping @alice please'),
		(3,'bob','alice','mail alice@example.com'),
		(4,'bob','alice','@Alice. and @alice-smith'),
		(5,'alice','carol','to carol'),
		(6,'bob','alice','only @alice-smith here')`); err != nil {
		t.Fatal(err)
	}
	sum, err := s.unreadSummary(ctx, "alice", nil)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Counts["dm:bob"] != 5 {
		t.Errorf("counts = %v", sum.Counts)
	}
	if sum.Mentions["dm:bob"] != 2 {
		t.Errorf("mentions = %v (want messages 2 and 4 only)", sum.Mentions)
	}
	if sum.Latest["dm:bob"] != 6 || sum.Latest["dm:carol"] != 5 {
		t.Errorf("latest = %v", sum.Latest)
	}
}

func TestOnlyThePeopleInADMCanReadIt(t *testing.T) {
	s := &Server{}
	m := &MessageOut{SenderUsername: "alice", RecipientUsername: "bob"}
	for _, u := range []string{"alice", "bob"} {
		if err := s.requireCanRead(t.Context(), u, m); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	if err := s.requireCanRead(t.Context(), "carol", m); err == nil {
		t.Error("carol may react to a DM she is not in")
	}
}
