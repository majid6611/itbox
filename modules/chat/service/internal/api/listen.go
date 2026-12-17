package api

import (
	"context"
	"log"
	"strconv"
	"time"
)

// ListenForExternalMessages pushes live the messages other parts of the
// platform write into this module's tables (today: the calendar telling
// someone they were invited). The writer inserts the row and then notifies
// the chat_new_message channel with the message id; without this the message
// would only show up the next time the person opened chat. Runs until ctx
// ends, and re-connects if the database connection drops.
func (s *Server) ListenForExternalMessages(ctx context.Context) {
	for ctx.Err() == nil {
		if err := s.listenOnce(ctx); err != nil && ctx.Err() == nil {
			log.Printf("listen for external messages: %v", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}
}

func (s *Server) listenOnce(ctx context.Context) error {
	conn, err := s.DB.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "LISTEN chat_new_message"); err != nil {
		return err
	}
	for {
		n, err := conn.Conn().WaitForNotification(ctx)
		if err != nil {
			return err
		}
		id, err := strconv.ParseInt(n.Payload, 10, 64)
		if err != nil {
			continue
		}
		m, err := s.loadMessage(ctx, id)
		if err != nil {
			continue
		}
		if err := s.pushMessage(ctx, m); err != nil {
			log.Printf("push external message %d: %v", id, err)
		}
	}
}
