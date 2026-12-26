package api

import (
	"context"
	"it-platform/chat/internal/dbx"
	"log"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"it-platform/chat/internal/auth"
	"it-platform/chat/internal/directory"
	"it-platform/chat/internal/hub"
	"it-platform/chat/internal/s3client"
)

const employeeSessionCookieName = "itp_employee_session"

type Server struct {
	DB  *pgxpool.Pool
	Hub *hub.Hub

	limiter *rateLimiter

	typingMu sync.Mutex
	typingAt map[string]time.Time
}

func NewRouter(s *Server) http.Handler {
	s.limiter = newRateLimiter()
	router := chi.NewMux()
	api := humachi.New(router, huma.DefaultConfig("Chat Module API", "1.0.0"))

	huma.Register(api, huma.Operation{
		OperationID: "chat-health",
		Method:      "GET",
		Path:        "/api/portal/chat/health",
		Summary:     "Health check",
	}, func(ctx context.Context, in *HealthInput) (*HealthOutput, error) {
		out := &HealthOutput{}
		out.Body.OK = true
		return out, nil
	})

	registerChannels(api, s)
	registerCustomGroups(api, s)
	registerMessages(api, s)
	registerAttachments(api, s)
	registerEditDelete(api, s)
	registerReadState(api, s)
	registerReactions(api, s)
	registerMute(api, s)
	registerSearch(api, s)

	// The WebSocket upgrade isn't a huma operation — it needs the raw
	// http.ResponseWriter/Request the coder/websocket library upgrades
	// directly, so it's registered on the chi router underneath instead.
	router.Get("/api/portal/chat/ws", s.handleWebSocket)

	return router
}

// internalError logs the real cause server-side and returns a generic 500
// to the client — the raw error text (a DB/LDAP/S3 driver message) can
// reveal internal infrastructure details and has no reason to leave this
// process for a failure the caller didn't cause.
func internalError(msg string, err error) huma.StatusError {
	log.Printf("%s: %v", msg, err)
	dbx.SystemLog("error", "%s: %v", msg, err)
	return huma.Error500InternalServerError(msg)
}

func (s *Server) requireEmployeeAuth(ctx context.Context, sessionToken string) (string, error) {
	username, err := auth.ValidateEmployeeSession(ctx, s.DB, sessionToken)
	if err != nil {
		return "", huma.Error401Unauthorized("not authenticated")
	}
	return username, nil
}

func (s *Server) chatS3Client(ctx context.Context) (*s3client.Client, bool, error) {
	return s3client.FromInstalledModules(ctx, s.DB)
}

func (s *Server) employeeGroups(ctx context.Context, username string) ([]string, error) {
	return directory.GroupsFor(ctx, s.DB, username)
}

// requireRecipientExists rejects a DM to someone who isn't a company user,
// which would otherwise be saved and sit unseen forever.
func (s *Server) requireRecipientExists(ctx context.Context, recipient string) error {
	users, err := directory.ListUsers(ctx, s.DB)
	if err != nil {
		return internalError("check recipient", err)
	}
	for _, u := range users {
		if u == recipient {
			return nil
		}
	}
	return huma.Error400BadRequest("no such user")
}

// memberOf reports whether channel is one of the person's own groups.
func memberOf(groups []string, channel string) bool {
	return channel != "" && slices.Contains(groups, channel)
}

// requireChannelMember rejects a group-channel request from anyone who isn't
// in that LDAP group — a channel is that group's own space, the same boundary
// a private custom group's membership check enforces, just backed by LDAP
// membership instead of a chat_group_members row.
func (s *Server) requireChannelMember(ctx context.Context, username, group string) error {
	mine, err := s.employeeGroups(ctx, username)
	if err != nil {
		return internalError("check group membership", err)
	}
	if !memberOf(mine, group) {
		return huma.Error403Forbidden("you're not a member of this channel")
	}
	return nil
}
