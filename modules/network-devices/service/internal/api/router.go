package api

import (
	"context"
	"log"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"it-platform/devices/internal/auth"
	"it-platform/devices/internal/dbx"
)

type Server struct {
	DB *pgxpool.Pool
	// ScanFile is where the scanner container leaves what it found.
	ScanFile string
}

func NewRouter(s *Server) http.Handler {
	router := chi.NewMux()
	api := humachi.New(router, huma.DefaultConfig("Network Devices Module API", "1.0.0"))

	registerDevices(api, s)

	return router
}

// internalError logs the real cause server-side and returns a generic 500:
// a database driver's message can reveal internals and has no reason to
// leave this process for a failure the caller didn't cause.
func internalError(msg string, err error) huma.StatusError {
	log.Printf("%s: %v", msg, err)
	dbx.SystemLog("error", "%s: %v", msg, err)
	return huma.Error500InternalServerError(msg)
}

// requireAdmin checks the admin session the core platform issued. The
// device list is for the administrator only; employees have no access.
func (s *Server) requireAdmin(ctx context.Context, sessionToken string) error {
	if _, err := auth.ValidateAdminSession(ctx, s.DB, sessionToken); err != nil {
		return huma.Error401Unauthorized("not authenticated")
	}
	return nil
}
