package api

import (
	"context"
	"errors"

	"github.com/danielgtaylor/huma/v2"
)

// The only reactions there are. A fixed set keeps them easy to render,
// impossible to abuse, and one tap to use.
var allowedReactions = map[string]bool{"👍": true, "❤️": true, "😂": true, "🎉": true, "😮": true, "🙏": true}

type ReactInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	ID           int64  `path:"id"`
	Body         struct {
		Emoji string `json:"emoji"`
	}
}

type ReactOutput struct {
	Body MessageOut
}

func registerReactions(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "react-to-chat-message",
		Method:      "POST",
		Path:        "/api/portal/chat/messages/{id}/reactions",
		Summary:     "Add your reaction to a message, or take it back if you already reacted with it",
	}, func(ctx context.Context, in *ReactInput) (*ReactOutput, error) {
		username, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		if !allowedReactions[in.Body.Emoji] {
			return nil, huma.Error400BadRequest("that reaction isn't available")
		}
		msg, err := s.loadMessage(ctx, in.ID)
		if err != nil {
			return nil, err
		}
		if err := s.requireCanRead(ctx, username, msg); err != nil {
			return nil, err
		}
		if msg.DeletedAt != "" {
			return nil, huma.Error400BadRequest("can't react to a deleted message")
		}
		if err := s.toggleReaction(ctx, msg.ID, username, in.Body.Emoji); err != nil {
			return nil, internalError("save reaction", err)
		}
		reactions, err := s.reactionsFor(ctx, []int64{msg.ID})
		if err != nil {
			return nil, internalError("load reactions", err)
		}
		msg.Reactions = reactions[msg.ID]
		if err := s.pushUpdate(ctx, msg); err != nil {
			return nil, internalError("deliver reaction", err)
		}
		return &ReactOutput{Body: *msg}, nil
	})
}

// requireCanRead is the same rule history and attachments use: a message is
// only as visible as the conversation it was sent in.
func (s *Server) requireCanRead(ctx context.Context, username string, m *MessageOut) error {
	switch {
	case m.RecipientUsername != "":
		if username != m.SenderUsername && username != m.RecipientUsername {
			return huma.Error403Forbidden("this message was sent to someone else")
		}
	case m.GroupName != "":
		return s.requireChannelMember(ctx, username, m.GroupName)
	case m.CustomGroupID != 0:
		ok, err := s.isGroupMember(ctx, m.CustomGroupID, username)
		if err != nil {
			return internalError("check membership", err)
		}
		if !ok {
			return huma.Error403Forbidden("you're not a member of this group")
		}
	}
	return nil
}

func (s *Server) toggleReaction(ctx context.Context, messageID int64, username, emoji string) error {
	if !allowedReactions[emoji] {
		return errors.New("unknown reaction")
	}
	tag, err := s.DB.Exec(ctx, `DELETE FROM chat_reactions WHERE message_id = $1 AND username = $2 AND emoji = $3`, messageID, username, emoji)
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		return nil
	}
	_, err = s.DB.Exec(ctx, `INSERT INTO chat_reactions (message_id, username, emoji) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, messageID, username, emoji)
	return err
}

// reactionsFor groups each message's reactions by emoji, oldest emoji first,
// people in the order they reacted.
func (s *Server) reactionsFor(ctx context.Context, messageIDs []int64) (map[int64][]ReactionOut, error) {
	out := make(map[int64][]ReactionOut)
	if len(messageIDs) == 0 {
		return out, nil
	}
	rows, err := s.DB.Query(ctx, `
		SELECT message_id, emoji, username FROM chat_reactions
		WHERE message_id = ANY($1) ORDER BY created_at, username`, messageIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var emoji, user string
		if err := rows.Scan(&id, &emoji, &user); err != nil {
			return nil, err
		}
		list := out[id]
		found := false
		for i := range list {
			if list[i].Emoji == emoji {
				list[i].Users = append(list[i].Users, user)
				found = true
				break
			}
		}
		if !found {
			list = append(list, ReactionOut{Emoji: emoji, Users: []string{user}})
		}
		out[id] = list
	}
	return out, rows.Err()
}
