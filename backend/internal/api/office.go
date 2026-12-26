package api

// The Office module's editor (ONLYOFFICE). The employee's browser gets a
// signed config from us; ONLYOFFICE then fetches the file from us and hands
// saves back to us, so it never touches the share itself and the folder rules
// are the same as on the Files page.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"it-platform/backend/internal/filebrowser"
	"it-platform/backend/internal/office"
)

const (
	officeID     = "office"
	officePrefix = "/office-editor" // the module's path_routes entry
	// How ONLYOFFICE reaches this backend on the shared Docker network.
	officeBackendURL = "http://backend:8080"
	officeFileFor    = 24 * time.Hour
	officeSaveFor    = 30 * 24 * time.Hour
)

var errOfficeDown = huma.Error503ServiceUnavailable("The editor isn't available right now.")

var officeKinds = map[string]string{"docx": "word", "xlsx": "cell", "pptx": "slide"}

// officeService is the editor's logic with its surroundings passed in, so it
// can be tested without Docker or a directory.
type officeService struct {
	store *office.Store
	// secret is the key shared with ONLYOFFICE. running demands the module be
	// up; saves don't, because it saves while being stopped or updated.
	secret func(ctx context.Context, running bool) ([]byte, error)
	// who returns a person's file browser, and whether their account is active.
	who        func(ctx context.Context, user string) (*filebrowser.Browser, bool, error)
	editorAddr string
}

// officeClaims is what our own URLs carry. They are signed with a key derived
// from the shared one, so ONLYOFFICE's tokens and ours can't stand in for each
// other.
type officeClaims struct {
	K   string `json:"k"`
	U   string `json:"u"`
	P   string `json:"p"`
	Use string `json:"use"`
	Exp int64  `json:"exp"`
}

func urlKey(secret []byte) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte("itbox-url"))
	return m.Sum(nil)
}

func officeURL(secret []byte, endpoint string, c officeClaims, valid time.Duration) (string, error) {
	c.Use, c.Exp = endpoint, time.Now().Add(valid).Unix()
	tok, err := office.Sign(urlKey(secret), c)
	return officeBackendURL + "/api/office/" + endpoint + "?t=" + url.QueryEscape(tok), err
}

func (o *officeService) claims(ctx context.Context, r *http.Request, use string) (officeClaims, []byte, error) {
	var c officeClaims
	secret, err := o.secret(ctx, false)
	if err != nil {
		return c, nil, err
	}
	if err := office.Verify(urlKey(secret), r.URL.Query().Get("t"), &c); err != nil {
		return c, nil, err
	}
	if c.Use != use {
		return c, nil, errors.New("token is for something else")
	}
	return c, secret, nil
}

// config is what the browser gives to DocsAPI.DocEditor.
func (o *officeService) config(ctx context.Context, user, p, lang string) (map[string]any, error) {
	secret, err := o.secret(ctx, true)
	if err != nil {
		return nil, err
	}
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(p), "."))
	kind, ok := officeKinds[ext]
	if !ok {
		return nil, huma.Error400BadRequest("This kind of file can't be edited here.")
	}
	b, _, err := o.who(ctx, user)
	if err != nil {
		return nil, err
	}
	clean, e, err := b.Stat(ctx, p)
	if err != nil {
		return nil, fileError(err)
	}
	sess, err := o.store.Open(ctx, clean, e.Size, e.Modified)
	if err != nil {
		return nil, internalError("open editor session", err)
	}
	claims := officeClaims{K: sess.Key, U: user, P: clean}
	fileURL, err := officeURL(secret, "file", claims, officeFileFor)
	if err != nil {
		return nil, internalError("sign file link", err)
	}
	callbackURL, err := officeURL(secret, "callback", claims, officeSaveFor)
	if err != nil {
		return nil, internalError("sign save link", err)
	}
	switch lang {
	case "en", "fa", "fr", "es":
	default:
		lang = "en"
	}
	cfg := map[string]any{
		"documentType": kind,
		"width":        "100%",
		"height":       "100%",
		"document": map[string]any{
			"fileType": ext,
			"key":      sess.Key,
			"title":    path.Base(clean),
			"url":      fileURL,
		},
		"editorConfig": map[string]any{
			"callbackUrl":   callbackURL,
			"lang":          lang,
			"user":          map[string]any{"id": user, "name": user},
			"customization": map[string]any{"forcesave": true}, // Ctrl+S writes to the drive
		},
	}
	token, err := office.Sign(secret, cfg)
	if err != nil {
		return nil, internalError("sign editor config", err)
	}
	cfg["token"] = token
	return cfg, nil
}

func (o *officeService) create(ctx context.Context, user, dir, kind, name string) (string, error) {
	if _, err := o.secret(ctx, true); err != nil {
		return "", err
	}
	b, _, err := o.who(ctx, user)
	if err != nil {
		return "", err
	}
	saved, err := b.NewDocument(ctx, dir, kind, name)
	if err != nil {
		return "", fileError(err)
	}
	return strings.TrimPrefix(saved, "/"), nil
}

// serveFile is ONLYOFFICE fetching the document it is about to open.
func (o *officeService) serveFile(w http.ResponseWriter, r *http.Request) {
	c, _, err := o.claims(r.Context(), r, "file")
	if err != nil {
		http.Error(w, "not allowed", http.StatusForbidden)
		return
	}
	b, active, err := o.who(r.Context(), c.U)
	if err != nil || !active {
		http.Error(w, "not available", http.StatusForbidden)
		return
	}
	rc, _, _, err := b.Open(r.Context(), c.P)
	if err != nil {
		writeFileError(w, err)
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = io.Copy(w, rc)
}

func finishResponse(resp *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	resp.Body.Close()
}

type officeCallback struct {
	Key    string   `json:"key"`
	Status int      `json:"status"`
	URL    string   `json:"url"`
	Users  []string `json:"users"`
}

// ONLYOFFICE's callback statuses.
const (
	officeMustSave  = 2 // everyone left, here is the result
	officeClosed    = 4 // everyone left, nothing changed
	officeForceSave = 6 // saved while still open (Ctrl+S)
)

// signedCallback returns only what ONLYOFFICE signed: the token in the body,
// or in the Authorization header, where the data sits under "payload".
func signedCallback(secret []byte, r *http.Request) (officeCallback, error) {
	var body struct {
		Token string `json:"token"`
	}
	var cb officeCallback
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		return cb, err
	}
	if body.Token != "" {
		return cb, office.Verify(secret, body.Token, &cb)
	}
	var wrapped struct {
		Payload officeCallback `json:"payload"`
	}
	err := office.Verify(secret, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), &wrapped)
	return wrapped.Payload, err
}

// serveCallback saves. It answers {"error":0} only when the work is safely on
// the share; anything else makes ONLYOFFICE keep it and tell the person.
func (o *officeService) serveCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if err := o.handleCallback(r); err != nil {
		log.Printf("office save: %v", err)
		io.WriteString(w, `{"error":1}`)
		return
	}
	io.WriteString(w, `{"error":0}`)
}

func (o *officeService) handleCallback(r *http.Request) error {
	ctx := r.Context()
	c, secret, err := o.claims(ctx, r, "callback")
	if err != nil {
		return err
	}
	cb, err := signedCallback(secret, r)
	if err != nil {
		return fmt.Errorf("unsigned or bad request: %w", err)
	}
	if cb.Key != c.K {
		return errors.New("the request is for another document")
	}
	switch cb.Status {
	case officeClosed:
		return o.store.Close(ctx, c.K)
	case officeMustSave, officeForceSave:
	case 3, 7:
		return fmt.Errorf("the editor couldn't prepare %s for saving", c.P)
	default:
		return nil // someone joined or left
	}
	user := c.U
	if len(cb.Users) > 0 && filebrowser.ValidName(cb.Users[0]) == nil {
		user = cb.Users[0]
	}
	b, active, err := o.who(ctx, user)
	if err != nil {
		return err
	}
	file, err := o.download(ctx, cb.URL)
	if err != nil {
		return err
	}
	defer func() { file.Close(); os.Remove(file.Name()) }()

	var target string
	if active {
		target, err = o.store.Save(ctx, b, c.K, file)
	}
	// A disabled account, or a session we no longer know: keep the work, in
	// the person's own folder or beside the file.
	switch {
	case !active:
		target, err = b.SaveCopy(ctx, "/"+user+"/"+path.Base(c.P), file)
	case errors.Is(err, office.ErrNoSession):
		target, err = b.SaveCopy(ctx, c.P, file)
	}
	if err != nil {
		return fmt.Errorf("save %s: %w", c.P, err)
	}
	if target != c.P {
		log.Printf("office: %s was changed or is out of reach, saved as %s", c.P, target)
	}
	if cb.Status == officeMustSave {
		return o.store.Close(ctx, c.K)
	}
	return nil
}

// download fetches the edited document from the editor into a temporary file,
// so the share is only touched once we have all of it. Only the path of the
// given URL is used: the host is always the editor's own.
func (o *officeService) download(ctx context.Context, raw string) (*os.File, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("bad download address: %w", err)
	}
	target := url.URL{Scheme: "http", Host: o.editorAddr, Path: strings.TrimPrefix(u.Path, officePrefix), RawQuery: u.RawQuery}
	req, err := http.NewRequestWithContext(ctx, "GET", target.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch the edited file: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch the edited file: status %d", resp.StatusCode)
	}
	f, err := os.CreateTemp("", "office-*")
	if err != nil {
		return nil, err
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, maxUploadBytes+1))
	if err == nil && (n == 0 || n > maxUploadBytes) {
		err = fmt.Errorf("the edited file is %d bytes", n)
	}
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		f.Close()
		os.Remove(f.Name())
		return nil, err
	}
	return f, nil
}

// The free edition of ONLYOFFICE runs without a database: what people have
// typed exists only in its memory until it is saved. Asking it to save every
// open document is what limits a crash, reboot or power cut to the last minute.
const officeAutosaveEvery = time.Minute

func (o *officeService) autosave(ctx context.Context) {
	secret, err := o.secret(ctx, true)
	if err != nil {
		return // not installed, or switched off
	}
	keys, err := o.store.Keys(ctx)
	if err != nil {
		log.Printf("office autosave: %v", err)
		return
	}
	for _, key := range keys {
		if err := o.forceSave(ctx, secret, key); err != nil {
			log.Printf("office autosave: %v", err)
			return // the editor isn't answering; try again next time
		}
	}
}

// forceSave asks for a save callback. The editor answers with an error code
// when there is nothing new or it no longer has the document: both are fine.
func (o *officeService) forceSave(ctx context.Context, secret []byte, key string) error {
	command := map[string]any{"c": "forcesave", "key": key}
	token, err := office.Sign(secret, command)
	if err != nil {
		return err
	}
	command["token"] = token
	body, err := json.Marshal(command)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	target := url.URL{Scheme: "http", Host: o.editorAddr, Path: "/command", RawQuery: url.Values{"shardkey": {key}}.Encode()}
	req, err := http.NewRequestWithContext(ctx, "POST", target.String(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	finishResponse(resp)
	return nil
}

func (s *Server) startOfficeAutosave(ctx context.Context) {
	go func() {
		for waitForRetry(ctx, officeAutosaveEvery) {
			s.office().autosave(ctx)
		}
	}()
}

// ---- wiring ----

func (s *Server) office() *officeService {
	s.officeOnce.Do(func() {
		s.officeSvc = &officeService{
			store:      office.NewStore(s.DB),
			secret:     s.officeSecret,
			who:        s.officePerson,
			editorAddr: s.Modules.ServiceAddr(officeID, "onlyoffice", 80),
		}
	})
	return s.officeSvc
}

func (s *Server) officeSecret(ctx context.Context, running bool) ([]byte, error) {
	status, ok, err := s.Modules.GetInstalled(ctx, officeID)
	if err != nil {
		return nil, internalError("check office module", err)
	}
	if !ok || (running && status.Status != "running") || status.Config["jwt_secret"] == "" {
		return nil, errOfficeDown
	}
	return []byte(status.Config["jwt_secret"]), nil
}

func (s *Server) officePerson(ctx context.Context, user string) (*filebrowser.Browser, bool, error) {
	c, err := s.fileshareClient(ctx)
	if err != nil {
		return nil, false, err
	}
	// Without the directory we can't know their group, and "no group" would
	// wrongly send a group file's save somewhere else.
	if _, available, err := s.directoryClient(ctx); err != nil || !available {
		return nil, false, errors.New("the user directory isn't available")
	}
	group, err := s.employeeGroup(ctx, user)
	if err != nil {
		return nil, false, err
	}
	var disabled bool
	if err := s.DB.QueryRow(ctx, `SELECT EXISTS(SELECT FROM disabled_users WHERE lower(username) = lower($1))`, user).Scan(&disabled); err != nil {
		return nil, false, err
	}
	return filebrowser.New(c, user, group, s.fileIndex()), !disabled, nil
}

type OfficeConfigInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	Path         string `query:"path"`
	Lang         string `query:"lang"`
}
type OfficeConfigOutput struct {
	Body struct {
		ScriptURL string         `json:"script_url"`
		Config    map[string]any `json:"config"`
	}
}

type OfficeNewBody struct {
	Path string `json:"path" doc:"the folder to make it in"`
	Kind string `json:"kind" enum:"docx,xlsx,pptx"`
	Name string `json:"name"`
}
type OfficeNewInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	Body         OfficeNewBody
}
type OfficeNewOutput struct {
	Body struct {
		Path string `json:"path"`
	}
}

func registerOffice(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "office-config", Method: "GET", Path: "/api/portal/office/config",
		Summary: "Open a document in the editor",
	}, func(ctx context.Context, in *OfficeConfigInput) (*OfficeConfigOutput, error) {
		user, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		cfg, err := s.office().config(ctx, user, in.Path, in.Lang)
		if err != nil {
			return nil, fileError(err)
		}
		out := &OfficeConfigOutput{}
		out.Body.ScriptURL = officePrefix + "/web-apps/apps/api/documents/api.js"
		out.Body.Config = cfg
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "office-new", Method: "POST", Path: "/api/portal/office/new",
		Summary: "Create a blank document",
	}, func(ctx context.Context, in *OfficeNewInput) (*OfficeNewOutput, error) {
		user, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		p, err := s.office().create(ctx, user, in.Body.Path, in.Body.Kind, in.Body.Name)
		if err != nil {
			return nil, err
		}
		out := &OfficeNewOutput{}
		out.Body.Path = p
		return out, nil
	})
}
