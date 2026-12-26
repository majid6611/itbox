// Package app records a call's audio as the video bridge sends it, has it
// turned into text afterwards, and serves the result to the people who may
// read it.
package app

import (
	"context"
	"net"
	"net/http"
	"path/filepath"
	"strconv"

	"github.com/jackc/pgx/v5/pgxpool"
)

type App struct {
	DB     *pgxpool.Pool
	Spool  string // audio waiting to be transcribed, one folder per transcript
	Engine string // base URL of the speech-to-text service
	Groups func(ctx context.Context, username string) ([]string, error)
	// From reports whether a request comes from the named server.
	From func(r *http.Request, host string) bool
}

// FromHost compares the caller's address with the host's. Only the call's own
// servers may hand us audio and names.
func FromHost(r *http.Request, host string) bool {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	addrs, err := net.DefaultResolver.LookupHost(r.Context(), host)
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if a == ip {
			return true
		}
	}
	return false
}

func (a *App) dir(id int64) string { return filepath.Join(a.Spool, strconv.FormatInt(id, 10)) }
