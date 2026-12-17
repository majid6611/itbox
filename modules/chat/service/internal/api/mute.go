package api

import (
	"context"
	"strings"

	"github.com/danielgtaylor/huma/v2"
)

type MutedInput struct {
	SessionToken string `cookie:"itp_employee_session"`
}

type MutedOutput struct {
	Body struct {
		Keys []string `json:"keys"`
	}
}

type SetMutedInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	Body         struct {
		Key   string `json:"key"`
		Muted bool   `json:"muted"`
	}
}

// validThreadKey accepts "group:<name>", "custom:<id>" and "dm:<username>".
func validThreadKey(key string) bool {
	return len(key) <= 200 && (strings.HasPrefix(key, "group:") || strings.HasPrefix(key, "custom:") || strings.HasPrefix(key, "dm:"))
}

func registerMute(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "get-chat-muted",
		Method:      "GET",
		Path:        "/api/portal/chat/muted",
		Summary:     "The conversations the caller has muted",
	}, func(ctx context.Context, in *MutedInput) (*MutedOutput, error) {
		username, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		keys, err := s.mutedKeys(ctx, username)
		if err != nil {
			return nil, internalError("load muted", err)
		}
		out := &MutedOutput{}
		out.Body.Keys = keys
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "set-chat-muted",
		Method:      "PUT",
		Path:        "/api/portal/chat/muted",
		Summary:     "Mute or unmute a conversation for the caller",
	}, func(ctx context.Context, in *SetMutedInput) (*ActionOutput, error) {
		username, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		if !validThreadKey(in.Body.Key) {
			return nil, huma.Error400BadRequest("bad thread key")
		}
		if err := s.setMuted(ctx, username, in.Body.Key, in.Body.Muted); err != nil {
			return nil, internalError("save mute", err)
		}
		out := &ActionOutput{}
		out.Body.Success = true
		return out, nil
	})
}

func (s *Server) mutedKeys(ctx context.Context, username string) ([]string, error) {
	rows, err := s.DB.Query(ctx, `SELECT target_key FROM chat_muted WHERE username = $1 ORDER BY target_key`, username)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := []string{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

func (s *Server) setMuted(ctx context.Context, username, key string, muted bool) error {
	if muted {
		_, err := s.DB.Exec(ctx, `INSERT INTO chat_muted (username, target_key) VALUES ($1, $2) ON CONFLICT DO NOTHING`, username, key)
		return err
	}
	_, err := s.DB.Exec(ctx, `DELETE FROM chat_muted WHERE username = $1 AND target_key = $2`, username, key)
	return err
}
