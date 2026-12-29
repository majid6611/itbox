package api

// The Office module's editor (ONLYOFFICE). The employee's browser gets a
// signed config from us; ONLYOFFICE then fetches the file from us and hands
// saves back to us, so it never touches the share itself and the folder rules
// are the same as on the Files page.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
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
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"it-platform/backend/internal/directory"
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
	// How long a signed editor config can be used to get into a document.
	officeConfigFor = 5 * time.Minute
)

var errOfficeDown = huma.Error503ServiceUnavailable("The editor isn't available right now.")

// errRefused marks a callback that trying again would not help.
var errRefused = errors.New("refused")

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
	flushing   sync.Mutex // one writer of held documents at a time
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
		return c, nil, fmt.Errorf("%w: %v", errRefused, err)
	}
	if c.Use != use {
		return c, nil, fmt.Errorf("%w: token is for something else", errRefused)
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
	// Work still waiting for the share goes first, so what opens is current.
	o.retryPending(ctx)
	clean, e, err := b.Stat(ctx, p)
	if err != nil {
		return nil, fileError(err)
	}
	sess, err := o.store.Open(ctx, clean, e.Size, e.Modified)
	if err != nil {
		return nil, internalError("open editor session", err)
	}
	if err := o.store.Join(ctx, sess.Key, user); err != nil {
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
	cfg["exp"] = time.Now().Add(officeConfigFor).Unix()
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

// The old formats ONLYOFFICE can read but we don't edit, and what each becomes.
var officeOld = map[string]string{"doc": "docx", "xls": "xlsx", "ppt": "pptx"}

var errCantConvert = huma.Error422UnprocessableEntity("This file couldn't be converted. It may be damaged or protected with a password.")

// convert puts a copy in the current format beside an old Office file, and
// returns the copy's path. The original is left as it is.
func (o *officeService) convert(ctx context.Context, user, p string) (string, error) {
	secret, err := o.secret(ctx, true)
	if err != nil {
		return "", err
	}
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(p), "."))
	newExt, ok := officeOld[ext]
	if !ok {
		return "", huma.Error400BadRequest("This kind of file can't be converted.")
	}
	b, _, err := o.who(ctx, user)
	if err != nil {
		return "", err
	}
	clean, _, err := b.Stat(ctx, p)
	if err != nil {
		return "", fileError(err)
	}
	// A new key every time: ONLYOFFICE caches conversions by it.
	key := rand.Text()
	fileURL, err := officeURL(secret, "file", officeClaims{K: key, U: user, P: clean}, officeConfigFor)
	if err != nil {
		return "", internalError("sign file link", err)
	}
	result, err := o.askToConvert(ctx, secret, map[string]any{
		"async": false, "key": key, "url": fileURL, "filetype": ext, "outputtype": newExt,
	})
	if err != nil {
		log.Printf("office convert: %v", err)
		return "", errOfficeDown
	}
	if result.Error != 0 || !result.Done {
		log.Printf("office convert: %s: editor error %d", clean, result.Error)
		return "", errCantConvert
	}
	file, err := o.download(ctx, result.URL)
	if err != nil {
		return "", internalError("fetch the converted file", err)
	}
	defer func() { file.Close(); os.Remove(file.Name()) }()

	name := path.Base(clean)
	saved, err := b.Upload(ctx, path.Dir(clean), strings.TrimSuffix(name, path.Ext(name))+"."+newExt, file)
	if err != nil {
		return "", fileError(err)
	}
	return strings.TrimPrefix(path.Join(path.Dir(clean), saved), "/"), nil
}

type officeConversion struct {
	Done  bool   `json:"endConvert"`
	URL   string `json:"fileUrl"`
	Error int    `json:"error"`
}

func (o *officeService) askToConvert(ctx context.Context, secret []byte, request map[string]any) (officeConversion, error) {
	var result officeConversion
	token, err := office.Sign(secret, request)
	if err != nil {
		return result, err
	}
	request["token"] = token
	body, err := json.Marshal(request)
	if err != nil {
		return result, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	target := url.URL{Scheme: "http", Host: o.editorAddr, Path: "/ConvertService.ashx"}
	req, err := http.NewRequestWithContext(ctx, "POST", target.String(), bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json") // it answers in XML otherwise
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return result, err
	}
	defer finishResponse(resp)
	if resp.StatusCode != http.StatusOK {
		return result, fmt.Errorf("status %d", resp.StatusCode)
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&result)
	return result, err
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

// serveCallback saves. It answers {"error":0} only when the work is safe: on
// the share, or held here until it can be. ONLYOFFICE tries again only on 5xx.
func (o *officeService) serveCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if err := o.handleCallback(r); err != nil {
		log.Printf("office save: %v", err)
		if !errors.Is(err, errRefused) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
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
		return fmt.Errorf("%w: unsigned or bad request: %v", errRefused, err)
	}
	if cb.Key != c.K {
		return fmt.Errorf("%w: the request is for another document", errRefused)
	}
	switch cb.Status {
	case officeClosed:
		return o.store.Close(ctx, c.K)
	case officeMustSave, officeForceSave:
	case 3, 7:
		return fmt.Errorf("%w: the editor couldn't prepare %s for saving", errRefused, c.P)
	default:
		return nil // someone joined or left
	}
	editor := c.U
	if len(cb.Users) > 0 && filebrowser.ValidName(cb.Users[0]) == nil {
		editor = cb.Users[0]
	}
	file, err := o.download(ctx, cb.URL)
	if err != nil {
		return err
	}
	defer func() { file.Close(); os.Remove(file.Name()) }()

	err = o.write(ctx, c.K, c.P, []string{editor, c.U}, file)
	if cb.Status != officeMustSave {
		// The document is still open, so the editor keeps it for next time.
		return err
	}
	if err == nil {
		return o.store.Close(ctx, c.K)
	}
	// Everyone has left: nobody else will try again, so we keep it.
	log.Printf("office: %v; keeping the document until it can be written", err)
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return err
	}
	return o.store.Hold(ctx, c.K, c.P, editor, data)
}

// write puts one version of a document on the share. first is who to try
// before the rest of the people who have it open: the last editor.
func (o *officeService) write(ctx context.Context, key, p string, first []string, body io.Reader) error {
	sess, err := o.store.Get(ctx, key)
	known := !errors.Is(err, office.ErrNoSession)
	if err != nil && known {
		return err
	}
	target, people := p, first
	if known {
		target = sess.Target
		recent := slices.Clone(sess.Users)
		slices.Reverse(recent)
		// The editor first, then whoever was here most recently.
		people = append(append([]string{first[0]}, recent...), first[1:]...)
	}
	b, err := o.saver(ctx, target, people)
	if err != nil {
		return err
	}
	saved := ""
	if known {
		saved, err = o.store.Save(ctx, b, key, body)
	} else {
		saved, err = b.SaveCopy(ctx, p, body)
	}
	if err != nil {
		return fmt.Errorf("save %s: %w", p, err)
	}
	if saved != target {
		log.Printf("office: %s was changed or is out of reach, saved as %s", target, saved)
	}
	return nil
}

// saver chooses whose folder rights a save is made with. The document holds
// everyone's work, so anyone in it who may still use its folder will do. If
// nobody may, it goes to one person's own folder.
func (o *officeService) saver(ctx context.Context, target string, people []string) (*filebrowser.Browser, error) {
	var active, inactive *filebrowser.Browser
	for _, user := range people {
		b, on, err := o.who(ctx, user)
		if err != nil {
			return nil, err
		}
		switch {
		case on && b.CanReach(target):
			return b, nil
		case on && active == nil:
			active = b
		case !on && inactive == nil:
			inactive = b.OwnOnly()
		}
	}
	if active != nil {
		return active, nil
	}
	return inactive, nil
}

// retryPending writes the documents that couldn't be saved when they were
// closed.
func (o *officeService) retryPending(ctx context.Context) {
	o.flushing.Lock()
	defer o.flushing.Unlock()
	keys, err := o.store.Held(ctx)
	if err != nil {
		log.Printf("office: %v", err)
		return
	}
	for _, key := range keys {
		if err := o.writeHeld(ctx, key); err != nil {
			log.Printf("office: still waiting to save: %v", err)
		}
	}
}

func (o *officeService) writeHeld(ctx context.Context, key string) error {
	sess, err := o.store.Get(ctx, key)
	if err != nil {
		return err
	}
	if len(sess.Users) == 0 {
		return fmt.Errorf("%s: nobody to save it as", sess.Path)
	}
	data, err := o.store.HeldData(ctx, key)
	if err != nil {
		return err
	}
	last := sess.Users[len(sess.Users)-1]
	if err := o.write(ctx, key, sess.Path, []string{last}, bytes.NewReader(data)); err != nil {
		return err
	}
	return o.store.Close(ctx, key)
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
	open, err := o.store.Live(ctx)
	if err != nil {
		log.Printf("office autosave: %v", err)
		return
	}
	for _, sess := range open {
		err := o.dropLost(ctx, secret, sess)
		if err == nil {
			// The editor answers with an error code when there is nothing new
			// or it no longer has the document: both are fine.
			err = o.command(ctx, secret, sess.Key, map[string]any{"c": "forcesave", "key": sess.Key})
		}
		if err != nil {
			log.Printf("office autosave: %v", err)
			return // the editor isn't answering; try again next time
		}
	}
}

// dropLost puts out of a document anyone who may no longer use its folder:
// disabled, deleted or taken out of the group while they had it open.
func (o *officeService) dropLost(ctx context.Context, secret []byte, sess office.Session) error {
	var lost []string
	for _, user := range sess.Users {
		b, on, err := o.who(ctx, user)
		if err != nil {
			log.Printf("office: can't check %s's access: %v", user, err)
			return nil // can't tell; saving still matters
		}
		if !on || !b.CanReach(sess.Target) {
			lost = append(lost, user)
		}
	}
	if len(lost) == 0 {
		return nil
	}
	return o.command(ctx, secret, sess.Key, map[string]any{"c": "drop", "key": sess.Key, "users": lost})
}

// command sends one signed request to the editor about a document.
func (o *officeService) command(ctx context.Context, secret []byte, key string, command map[string]any) error {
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
			o := s.office()
			o.retryPending(ctx) // even with the editor switched off
			o.autosave(ctx)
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
	// Without the directory we can't know their groups, and "no groups" would
	// wrongly send a group file's save somewhere else.
	dir, available, err := s.directoryClient(ctx)
	if err != nil || !available {
		return nil, false, errors.New("the user directory isn't available")
	}
	groups, err := s.employeeGroups(ctx, user)
	if err != nil {
		return nil, false, err
	}
	// A deleted account leaves no disabled flag behind, only its absence.
	people, err := dir.ListUsers()
	if err != nil {
		return nil, false, err
	}
	listed := slices.ContainsFunc(people, func(u directory.User) bool { return strings.EqualFold(u.Username, user) })
	var disabled bool
	if err := s.DB.QueryRow(ctx, `SELECT EXISTS(SELECT FROM disabled_users WHERE lower(username) = lower($1))`, user).Scan(&disabled); err != nil {
		return nil, false, err
	}
	return filebrowser.New(c, user, groups, s.fileIndex()), listed && !disabled, nil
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

type OfficeConvertInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	Body         struct {
		Path string `json:"path"`
	}
}

func registerOffice(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "office-convert", Method: "POST", Path: "/api/portal/office/convert",
		Summary: "Make an editable copy of an old Office file",
	}, func(ctx context.Context, in *OfficeConvertInput) (*OfficeNewOutput, error) {
		user, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		p, err := s.office().convert(ctx, user, in.Body.Path)
		if err != nil {
			return nil, err
		}
		out := &OfficeNewOutput{}
		out.Body.Path = p
		return out, nil
	})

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
