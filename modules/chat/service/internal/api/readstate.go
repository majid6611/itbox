package api

import (
	"context"
	"fmt"
	"regexp"

	"github.com/danielgtaylor/huma/v2"
)

type UnreadInput struct {
	SessionToken string `cookie:"itp_employee_session"`
}

type UnreadOutput struct {
	Body struct {
		// Counts maps a thread key ("group:<name>", "custom:<id>",
		// "dm:<username>") to its number of unread messages from others.
		Counts map[string]int `json:"counts"`
		// Mentions is how many of those unread messages mention the caller
		// (@username), per thread — they still count when it is muted.
		Mentions map[string]int `json:"mentions"`
		// Latest is the id of the newest message in each thread, so the
		// client can list conversations by recent activity.
		Latest map[string]int64 `json:"latest"`
	}
}

type MarkReadInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	Body         struct {
		Key       string `json:"key"`
		MessageID int64  `json:"message_id"`
	}
}

// A thread with no read-state row counts as read up to the baseline set by
// the migration (see 0004_read_state.sql), so an existing install's old
// history doesn't all show up as unread.
const baselineSQL = `COALESCE((SELECT message_id FROM chat_read_baseline WHERE id = 1), 0)`

func registerReadState(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "get-chat-unread",
		Method:      "GET",
		Path:        "/api/portal/chat/unread",
		Summary:     "Unread message counts per thread, for the caller",
	}, func(ctx context.Context, in *UnreadInput) (*UnreadOutput, error) {
		username, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		groups, err := s.employeeGroups(ctx, username)
		if err != nil {
			return nil, internalError("look up group", err)
		}
		sum, err := s.unreadSummary(ctx, username, groups)
		if err != nil {
			return nil, internalError("count unread", err)
		}

		out := &UnreadOutput{}
		out.Body.Counts, out.Body.Mentions, out.Body.Latest = sum.Counts, sum.Mentions, sum.Latest
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "mark-chat-read",
		Method:      "POST",
		Path:        "/api/portal/chat/read",
		Summary:     "Record that the caller has read a thread up to a message id",
	}, func(ctx context.Context, in *MarkReadInput) (*ActionOutput, error) {
		username, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		key := in.Body.Key
		if in.Body.MessageID <= 0 || !validThreadKey(key) {
			return nil, huma.Error400BadRequest("bad thread key or message id")
		}
		// Only ever moves forward: an older tab marking an earlier message
		// must not un-read what another tab already read.
		_, err = s.DB.Exec(ctx, `
			INSERT INTO chat_read_state (username, target_key, last_read_id) VALUES ($1, $2, $3)
			ON CONFLICT (username, target_key) DO UPDATE
			SET last_read_id = GREATEST(chat_read_state.last_read_id, EXCLUDED.last_read_id)
		`, username, key, in.Body.MessageID)
		if err != nil {
			return nil, internalError("save read state", err)
		}
		out := &ActionOutput{}
		out.Body.Success = true
		return out, nil
	})
}

func (s *Server) addCounts(ctx context.Context, into map[string]int, query string, args ...any) error {
	rows, err := s.DB.Query(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var n int
		if err := rows.Scan(&key, &n); err != nil {
			return err
		}
		into[key] = n
	}
	return rows.Err()
}

type unreadSummary struct {
	Counts   map[string]int
	Mentions map[string]int
	Latest   map[string]int64
}

// mentionPattern matches "@name" as its own word, ignoring case: not inside
// an email address or a longer name ("@alice-smith" is not "@alice"), and a
// full stop right after it ("hi @alice.") still counts.
func mentionPattern(username string) string {
	return `(^|[^[:alnum:]_.-])@` + regexp.QuoteMeta(username) + `($|[^[:alnum:]_-])`
}

// unreadSummary gathers, for one person, the unread count and unread-mention
// count per thread, and the newest message id per thread. groups are their
// LDAP group channels.
func (s *Server) unreadSummary(ctx context.Context, username string, groups []string) (*unreadSummary, error) {
	sum := &unreadSummary{Counts: map[string]int{}, Mentions: map[string]int{}, Latest: map[string]int64{}}
	pattern := mentionPattern(username)
	// Each unread query is run twice: as is, and narrowed to messages that
	// mention the person.
	type q struct {
		sql  string
		args []any
	}
	unread := []q{{`
		SELECT 'dm:' || m.sender_username, count(*)
		FROM chat_messages m
		LEFT JOIN chat_read_state r ON r.username = $1 AND r.target_key = 'dm:' || m.sender_username
		WHERE m.recipient_username = $1 AND m.deleted_at IS NULL
		  AND m.id > COALESCE(r.last_read_id, ` + baselineSQL + `)%s
		GROUP BY 1`, nil}, {`
		SELECT 'custom:' || m.custom_group_id, count(*)
		FROM chat_messages m
		JOIN chat_group_members gm ON gm.group_id = m.custom_group_id AND gm.username = $1
		LEFT JOIN chat_read_state r ON r.username = $1 AND r.target_key = 'custom:' || m.custom_group_id
		WHERE m.sender_username <> $1 AND m.deleted_at IS NULL
		  AND m.id > COALESCE(r.last_read_id, ` + baselineSQL + `)%s
		GROUP BY 1`, nil}}
	if len(groups) > 0 {
		unread = append(unread, q{`
			SELECT 'group:' || m.group_name, count(*)
			FROM chat_messages m
			LEFT JOIN chat_read_state r ON r.username = $1 AND r.target_key = 'group:' || m.group_name
			WHERE m.group_name = ANY($2) AND m.sender_username <> $1 AND m.deleted_at IS NULL
			  AND m.id > COALESCE(r.last_read_id, ` + baselineSQL + `)%s
			GROUP BY 1`, []any{groups}})
	}
	for _, u := range unread {
		args := append([]any{username}, u.args...)
		if err := addInto(ctx, s, sum.Counts, fmt.Sprintf(u.sql, ""), args...); err != nil {
			return nil, err
		}
		extra := fmt.Sprintf(" AND m.content ~* $%d", len(args)+1)
		if err := addInto(ctx, s, sum.Mentions, fmt.Sprintf(u.sql, extra), append(args, pattern)...); err != nil {
			return nil, err
		}
	}

	latest := []q{{`
		SELECT 'dm:' || CASE WHEN sender_username = $1 THEN recipient_username ELSE sender_username END, max(id)
		FROM chat_messages WHERE recipient_username IS NOT NULL AND (sender_username = $1 OR recipient_username = $1)
		GROUP BY 1`, nil}, {`
		SELECT 'custom:' || m.custom_group_id, max(m.id)
		FROM chat_messages m JOIN chat_group_members gm ON gm.group_id = m.custom_group_id AND gm.username = $1
		GROUP BY 1`, nil}}
	if len(groups) > 0 {
		latest = append(latest, q{`SELECT 'group:' || group_name, max(id) FROM chat_messages WHERE group_name = ANY($2) AND $1 <> '' GROUP BY 1`, []any{groups}})
	}
	for _, l := range latest {
		rows, err := s.DB.Query(ctx, l.sql, append([]any{username}, l.args...)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var key string
			var id int64
			if err := rows.Scan(&key, &id); err != nil {
				rows.Close()
				return nil, err
			}
			sum.Latest[key] = id
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return sum, nil
}

func addInto(ctx context.Context, s *Server, into map[string]int, query string, args ...any) error {
	return s.addCounts(ctx, into, query, args...)
}
