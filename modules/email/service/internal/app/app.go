// Package app is the Email module: the company's provider, each person's
// mailboxes, the local copy of their mail and what they can do with it.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"it-platform/email/internal/auth"
	"it-platform/email/internal/dbx"
	"it-platform/email/internal/mailx"
	"it-platform/email/internal/secret"
)

type App struct {
	DB  *pgxpool.Pool
	Box *secret.Box
	// Dir holds the original messages, one folder per account.
	Dir  string
	Mail mailx.Dialer
	// People lists every username in the company directory.
	People func(ctx context.Context) ([]string, error)
	// API is the HTTP client for provider APIs.
	API *http.Client

	mu      sync.Mutex
	workers map[int64]*worker
	syncing map[int64]*sync.Mutex // one pass per account at a time
}

// refusal is an answer a person can act on; anything else is our fault.
type refusal struct {
	status int
	detail string
}

func (r *refusal) Error() string { return r.detail }

func refuse(status int, detail string) error { return &refusal{status, detail} }

func bad(detail string) error { return refuse(http.StatusBadRequest, detail) }

var (
	errSignIn   = refuse(http.StatusUnauthorized, "Sign in first.")
	errNotFound = refuse(http.StatusNotFound, "That is not there any more.")
)

// download is a result sent as a file rather than as JSON.
type download struct {
	name string
	data []byte
}

const (
	portal = "/api/portal/email"
	admin  = "/api/email"
)

func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	emp := func(pattern string, h func(*http.Request, string) (any, error)) {
		method, path, _ := strings.Cut(pattern, " ")
		mux.HandleFunc(method+" "+portal+path, a.employee(h))
	}
	emp("GET /setup", a.setup)
	emp("POST /accounts", a.connect)
	emp("PUT /accounts/{id}", a.updateAccount)
	emp("DELETE /accounts/{id}", a.removeAccount)
	emp("POST /accounts/{id}/sync", a.syncNow)
	emp("GET /accounts/{id}/folders", a.folders)
	emp("GET /messages", a.list)
	emp("GET /messages/{id}", a.message)
	emp("GET /messages/{id}/files/{n}", a.file)
	emp("PATCH /messages/{id}", a.mark)
	emp("POST /messages/{id}/move", a.move)
	emp("DELETE /messages/{id}", a.delete)
	emp("POST /send", a.send)

	adm := func(pattern string, h func(*http.Request) (any, error)) {
		method, path, _ := strings.Cut(pattern, " ")
		mux.HandleFunc(method+" "+admin+path, a.admin(h))
	}
	adm("GET /settings", a.getSettings)
	adm("PUT /settings", a.putSettings)
	adm("DELETE /accounts/{id}", a.adminRemoveAccount)
	a.providerRoutes(adm)
	return mux
}

func (a *App) employee(h func(*http.Request, string) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie("itp_employee_session")
		if err != nil {
			answer(w, r, nil, errSignIn)
			return
		}
		user, err := auth.ValidateEmployeeSession(r.Context(), a.DB, c.Value)
		if errors.Is(err, auth.ErrInvalidSession) {
			err = errSignIn
		}
		if err == nil {
			err = jsonOnly(r)
		}
		if err != nil {
			answer(w, r, nil, err)
			return
		}
		// Attachments travel inside the JSON when sending.
		r.Body = http.MaxBytesReader(w, r.Body, maxRequest)
		out, err := h(r, user)
		answer(w, r, out, err)
	}
}

func (a *App) admin(h func(*http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie("itp_session")
		if err != nil {
			answer(w, r, nil, errSignIn)
			return
		}
		_, err = auth.ValidateAdminSession(r.Context(), a.DB, c.Value)
		if errors.Is(err, auth.ErrInvalidSession) {
			err = errSignIn
		}
		if err == nil {
			err = jsonOnly(r)
		}
		if err != nil {
			answer(w, r, nil, err)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		out, err := h(r)
		answer(w, r, out, err)
	}
}

// jsonOnly: a form on another page of this site can send a request with this
// person's cookie, but not one marked as JSON. DELETE and a bodiless POST are
// covered too, because a form can't use DELETE at all.
func jsonOnly(r *http.Request) error {
	if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch {
		if kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); kind != "application/json" {
			return refuse(http.StatusUnsupportedMediaType, "That request could not be read.")
		}
	}
	return nil
}

// answer writes a handler's result: nil means "done, nothing to say".
func answer(w http.ResponseWriter, r *http.Request, out any, err error) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	status := http.StatusOK
	if err != nil {
		var no *refusal
		var big *http.MaxBytesError
		switch {
		case errors.As(err, &no):
		case errors.As(err, &big):
			no = &refusal{http.StatusRequestEntityTooLarge, "That is too large to send."}
		case errors.Is(err, mailx.ErrPassword):
			no = &refusal{http.StatusBadRequest, "The mail server refused this address and password."}
		default:
			dbx.SystemLog("error", "%s %s: %v", r.Method, r.URL.Path, err)
			no = &refusal{http.StatusInternalServerError, "Something went wrong."}
		}
		status, out = no.status, map[string]string{"detail": no.detail}
	}
	switch v := out.(type) {
	case nil:
		w.WriteHeader(http.StatusNoContent)
	case download:
		// Always a download, never shown by the browser: the file came from a
		// stranger.
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": v.name}))
		w.Write(v.data)
	default:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
}

func read(r *http.Request, into any) error {
	if err := json.NewDecoder(r.Body).Decode(into); err != nil {
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			return err
		}
		return bad("That request could not be read.")
	}
	return nil
}

func pathID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		return 0, errNotFound
	}
	return id, nil
}

// found turns "no such row" into the answer for it.
func found(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound
	}
	return err
}
