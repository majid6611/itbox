package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"it-platform/backend/internal/db"
	"it-platform/backend/internal/filebrowser"
	"it-platform/backend/internal/office"
	"it-platform/backend/internal/testdb"
	"it-platform/backend/internal/webdavfs"
	"it-platform/backend/internal/webdavfs/fakedav"
)

var officeKey = []byte("editor-secret")

type officeFixture struct {
	t        *testing.T
	svc      *officeService
	dav      *fakedav.Server
	groups   map[string][]string
	disabled map[string]bool
	down     bool           // File Share is restarting
	asked    []string       // paths the fake editor was asked to serve
	convert  map[string]any // what the fake editor was asked to convert
	refuses  bool           // the fake editor can't convert it
}

func newOfficeFixture(t *testing.T) *officeFixture {
	t.Helper()
	ctx, pool := t.Context(), testdb.New(t)
	if err := db.Migrate(ctx, pool, "", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	f := &officeFixture{t: t, dav: fakedav.New(), groups: map[string][]string{"alice": {"sales"}, "carol": {"sales"}, "bob": {"hr"}}, disabled: map[string]bool{}}
	t.Cleanup(f.dav.Close)
	for _, d := range []string{"/alice", "/carol", "/bob", "/sales", "/hr", "/shared"} {
		f.dav.Dir(d)
	}
	f.dav.PutAt("/alice/a.docx", []byte("v1"), time.Now().Add(-time.Hour))
	f.dav.PutAt("/sales/plan.docx", []byte("v1"), time.Now().Add(-time.Hour))
	editor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ConvertService.ashx" {
			_ = json.NewDecoder(r.Body).Decode(&f.convert)
			if f.refuses {
				io.WriteString(w, `{"error":-3}`)
				return
			}
			io.WriteString(w, `{"endConvert":true,"fileUrl":"http://x.example/office-editor/cache/out.docx?md5=y"}`)
			return
		}
		f.asked = append(f.asked, r.URL.RequestURI())
		io.WriteString(w, "edited")
	}))
	t.Cleanup(editor.Close)
	f.svc = &officeService{
		store:  office.NewStore(pool),
		secret: func(context.Context, bool) ([]byte, error) { return officeKey, nil },
		who: func(_ context.Context, user string) (*filebrowser.Browser, bool, error) {
			addr := f.dav.URL
			if f.down {
				addr = "http://127.0.0.1:1"
			}
			c := webdavfs.NewClient(addr, "admin", "pw")
			return filebrowser.New(c, user, f.groups[user], filebrowser.NewIndex()), !f.disabled[user], nil
		},
		editorAddr: strings.TrimPrefix(editor.URL, "http://"),
	}
	return f
}

// open returns the two URLs ONLYOFFICE would be given, and the document key.
func (f *officeFixture) open(user, path string) (fileURL, callbackURL, key string) {
	f.t.Helper()
	cfg, err := f.svc.config(f.t.Context(), user, path, "en")
	if err != nil {
		f.t.Fatal(err)
	}
	var signed map[string]any
	if err := office.Verify(officeKey, cfg["token"].(string), &signed); err != nil {
		f.t.Fatalf("config token: %v", err)
	}
	doc := cfg["document"].(map[string]any)
	ed := cfg["editorConfig"].(map[string]any)
	return doc["url"].(string), ed["callbackUrl"].(string), doc["key"].(string)
}

func (f *officeFixture) callback(callbackURL string, secret []byte, claims map[string]any) string {
	f.t.Helper()
	_, body := f.post(callbackURL, secret, claims)
	return body
}

// post is callback with the HTTP status too: ONLYOFFICE retries only on 5xx.
func (f *officeFixture) post(callbackURL string, secret []byte, claims map[string]any) (int, string) {
	f.t.Helper()
	tok, _ := office.Sign(secret, claims)
	body, _ := json.Marshal(map[string]any{"token": tok, "status": 2, "url": "http://evil.example/x"})
	u, _ := url.Parse(callbackURL)
	w := httptest.NewRecorder()
	f.svc.serveCallback(w, httptest.NewRequest("POST", u.RequestURI(), bytes.NewReader(body)))
	return w.Code, strings.TrimSpace(w.Body.String())
}

func saved(user, key string, status int) map[string]any {
	return map[string]any{"key": key, "status": status, "users": []string{user},
		"url": "http://somewhere-else.example/office-editor/cache/files/out.docx?md5=x"}
}

func (f *officeFixture) read(user, p string) string {
	f.t.Helper()
	b, _, _ := f.svc.who(f.t.Context(), user)
	rc, _, _, err := b.Open(f.t.Context(), p)
	if err != nil {
		return "(missing)"
	}
	defer rc.Close()
	data, _ := io.ReadAll(rc)
	return string(data)
}

func status(err error) int {
	var se huma.StatusError
	if errors.As(err, &se) {
		return se.GetStatus()
	}
	return 0
}

func TestOfficeConfigRefuses(t *testing.T) {
	f := newOfficeFixture(t)
	f.dav.Put("/alice/a.pdf", []byte("x"))
	if _, err := f.svc.config(t.Context(), "bob", "alice/a.docx", "en"); status(err) != 404 {
		t.Errorf("another person's file: %v", err)
	}
	if _, err := f.svc.config(t.Context(), "alice", "alice/a.pdf", "en"); status(err) != 400 {
		t.Errorf("pdf: %v", err)
	}
	f.svc.secret = func(context.Context, bool) ([]byte, error) { return nil, errOfficeDown }
	if _, err := f.svc.config(t.Context(), "alice", "alice/a.docx", "en"); status(err) != 503 {
		t.Errorf("module off: %v", err)
	}
}

func TestOfficeConfigAndFile(t *testing.T) {
	f := newOfficeFixture(t)
	fileURL, callbackURL, _ := f.open("alice", "alice/a.docx")
	for _, u := range []string{fileURL, callbackURL} {
		if !strings.HasPrefix(u, "http://backend:8080/api/office/") {
			t.Errorf("url = %s", u)
		}
	}
	u, _ := url.Parse(fileURL)
	w := httptest.NewRecorder()
	f.svc.serveFile(w, httptest.NewRequest("GET", u.RequestURI(), nil))
	if w.Code != 200 || w.Body.String() != "v1" {
		t.Errorf("file = %d %q", w.Code, w.Body.String())
	}
	// Tokens don't cross over.
	c, _ := url.Parse(callbackURL)
	w = httptest.NewRecorder()
	f.svc.serveFile(w, httptest.NewRequest("GET", "/api/office/file?"+c.RawQuery, nil))
	if w.Code == 200 {
		t.Error("the callback token fetched the file")
	}
}

func TestOfficeCallbackNeedsSignature(t *testing.T) {
	f := newOfficeFixture(t)
	fileURL, callbackURL, key := f.open("alice", "alice/a.docx")
	if got := f.callback(callbackURL, []byte("wrong"), saved("alice", key, 2)); got == `{"error":0}` {
		t.Error("a wrongly signed callback was accepted")
	}
	if got := f.callback(fileURL, officeKey, saved("alice", key, 2)); got == `{"error":0}` {
		t.Error("the file token worked on the callback")
	}
	_, _, otherKey := f.open("alice", "sales/plan.docx")
	if got := f.callback(callbackURL, officeKey, saved("alice", otherKey, 2)); got == `{"error":0}` {
		t.Error("a callback for one document saved through another's address")
	}
	if f.read("alice", "alice/a.docx") != "v1" {
		t.Error("file changed")
	}
}

func TestOfficeCallbackSaves(t *testing.T) {
	f := newOfficeFixture(t)
	_, callbackURL, key := f.open("alice", "alice/a.docx")
	if got := f.callback(callbackURL, officeKey, saved("alice", key, 2)); got != `{"error":0}` {
		t.Fatalf("answer = %s", got)
	}
	if f.read("alice", "alice/a.docx") != "edited" {
		t.Error("not saved")
	}
	// Fetched from the editor's own address, without the public prefix,
	// whatever host the url named.
	if len(f.asked) != 1 || f.asked[0] != "/cache/files/out.docx?md5=x" {
		t.Errorf("asked = %v", f.asked)
	}
	if _, err := f.svc.store.Get(t.Context(), key); !errors.Is(err, office.ErrNoSession) {
		t.Error("status 2 must close the session")
	}
}

// While the document is still open the editor has it, so failing is right.
func TestOfficeSaveFailsWhileOpenAndShareIsDown(t *testing.T) {
	f := newOfficeFixture(t)
	_, callbackURL, key := f.open("alice", "alice/a.docx")
	f.down = true
	code, got := f.post(callbackURL, officeKey, saved("alice", key, 6))
	if code < 500 || got != `{"error":1}` {
		t.Errorf("answer = %d %s", code, got)
	}
	if _, err := f.svc.store.Get(t.Context(), key); err != nil {
		t.Errorf("the session must be kept: %v", err)
	}
}

// Once everyone has left nobody else will try again, so the platform must.
func TestOfficeFinalSaveIsKeptAndRetried(t *testing.T) {
	f := newOfficeFixture(t)
	_, callbackURL, key := f.open("alice", "alice/a.docx")
	f.down = true
	if got := f.callback(callbackURL, officeKey, saved("alice", key, 2)); got != `{"error":0}` {
		t.Fatalf("answer = %s", got)
	}
	f.svc.retryPending(t.Context()) // still down: must stay held
	f.down = false
	if f.read("alice", "alice/a.docx") != "v1" {
		t.Fatal("share was down")
	}
	// Opening it again writes the held work first, and starts afresh.
	_, _, again := f.open("alice", "alice/a.docx")
	if f.read("alice", "alice/a.docx") != "edited" {
		t.Error("the held work wasn't written")
	}
	if again == key {
		t.Error("a finished key was used again")
	}
	if _, err := f.svc.store.Get(t.Context(), key); !errors.Is(err, office.ErrNoSession) {
		t.Errorf("the written session must be gone: %v", err)
	}
}

func TestOfficeEditorUnreachableAsksForARetry(t *testing.T) {
	f := newOfficeFixture(t)
	_, callbackURL, key := f.open("alice", "alice/a.docx")
	f.svc.editorAddr = "127.0.0.1:1"
	if code, _ := f.post(callbackURL, officeKey, saved("alice", key, 2)); code < 500 {
		t.Errorf("status = %d, the editor only retries 5xx", code)
	}
}

// One person losing access must not take the shared document with them.
func TestOfficeSharedSaveUsesSomeoneWhoStillHasAccess(t *testing.T) {
	for name, change := range map[string]func(*officeFixture){
		"moved":    func(f *officeFixture) { f.groups["alice"] = []string{"hr"} },
		"disabled": func(f *officeFixture) { f.disabled["alice"] = true },
	} {
		t.Run(name, func(t *testing.T) {
			f := newOfficeFixture(t)
			f.open("carol", "sales/plan.docx")
			_, callbackURL, key := f.open("alice", "sales/plan.docx")
			change(f)
			if got := f.callback(callbackURL, officeKey, saved("alice", key, 6)); got != `{"error":0}` {
				t.Fatalf("answer = %s", got)
			}
			if f.read("carol", "sales/plan.docx") != "edited" {
				t.Error("the group file wasn't saved")
			}
			if f.dav.Has("/alice/plan (2).docx") {
				t.Error("the shared document went into one person's folder")
			}
		})
	}
}

func TestOfficeLoneDisabledEditorMakesOneCopy(t *testing.T) {
	f := newOfficeFixture(t)
	_, callbackURL, key := f.open("alice", "sales/plan.docx")
	f.disabled["alice"] = true
	f.callback(callbackURL, officeKey, saved("alice", key, 6))
	f.callback(callbackURL, officeKey, saved("alice", key, 6))
	if !f.dav.Has("/alice/plan (2).docx") || f.dav.Has("/alice/plan (3).docx") {
		t.Errorf("want exactly one copy: %v", f.dav.Paths())
	}
}

func TestOfficeDropsPeopleWhoLostAccess(t *testing.T) {
	f := newOfficeFixture(t)
	f.open("carol", "sales/plan.docx")
	_, _, key := f.open("alice", "sales/plan.docx")
	var dropped []string
	editor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			C, Key, Token string
			Users         []string
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.C == "drop" {
			var signed struct{ Users []string }
			if err := office.Verify(officeKey, body.Token, &signed); err != nil || !reflect.DeepEqual(signed.Users, body.Users) || body.Key != key {
				t.Errorf("bad drop command: %v", err)
			}
			dropped = append(dropped, body.Users...)
		}
		io.WriteString(w, `{"error":0}`)
	}))
	defer editor.Close()
	f.svc.editorAddr = strings.TrimPrefix(editor.URL, "http://")
	f.svc.autosave(t.Context())
	if len(dropped) != 0 {
		t.Fatalf("dropped people who have access: %v", dropped)
	}
	f.groups["alice"] = []string{"hr"}
	f.svc.autosave(t.Context())
	if !reflect.DeepEqual(dropped, []string{"alice"}) {
		t.Errorf("dropped = %v", dropped)
	}
}

// A copied editor config must not let someone back in later.
func TestOfficeConfigExpires(t *testing.T) {
	f := newOfficeFixture(t)
	cfg, err := f.svc.config(t.Context(), "alice", "alice/a.docx", "en")
	if err != nil {
		t.Fatal(err)
	}
	var signed struct {
		Exp int64 `json:"exp"`
	}
	if err := office.Verify(officeKey, cfg["token"].(string), &signed); err != nil {
		t.Fatal(err)
	}
	if left := time.Until(time.Unix(signed.Exp, 0)); left <= 0 || left > 10*time.Minute {
		t.Errorf("config is valid for %v", left)
	}
}

func TestOfficeSaveAfterGroupMoveOrDisable(t *testing.T) {
	for name, change := range map[string]func(*officeFixture){
		"moved":    func(f *officeFixture) { f.groups["alice"] = []string{"hr"} },
		"disabled": func(f *officeFixture) { f.disabled["alice"] = true },
	} {
		t.Run(name, func(t *testing.T) {
			f := newOfficeFixture(t)
			_, callbackURL, key := f.open("alice", "sales/plan.docx")
			change(f)
			if got := f.callback(callbackURL, officeKey, saved("alice", key, 2)); got != `{"error":0}` {
				t.Fatalf("answer = %s", got)
			}
			f.groups["alice"] = []string{"sales"}
			if f.read("alice", "sales/plan.docx") != "v1" {
				t.Error("wrote into the group folder")
			}
			if f.read("alice", "alice/plan (2).docx") != "edited" {
				t.Error("work must land in their own folder")
			}
		})
	}
}

func TestOfficeNewDocument(t *testing.T) {
	f := newOfficeFixture(t)
	got, err := f.svc.create(t.Context(), "alice", "alice", "docx", "Notes")
	if err != nil || got != "alice/Notes.docx" {
		t.Fatalf("create = %q, %v", got, err)
	}
	if _, err := f.svc.create(t.Context(), "alice", "bob", "docx", "Notes"); status(err) != 404 {
		t.Errorf("another folder: %v", err)
	}
}

// The free editor keeps unsaved typing only in memory, so the platform asks it
// to write every open document regularly.
func TestOfficeAutosaveAsksForEveryOpenDocument(t *testing.T) {
	f := newOfficeFixture(t)
	_, _, one := f.open("alice", "alice/a.docx")
	_, _, two := f.open("alice", "sales/plan.docx")
	asked := map[string]string{}
	editor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			C, Key, Token string
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		var signed struct{ C, Key string }
		if err := office.Verify(officeKey, body.Token, &signed); err != nil || signed.C != body.C || signed.Key != body.Key {
			t.Errorf("unsigned command: %v", err)
		}
		asked[body.Key] = body.C + " " + r.URL.Path + " " + r.URL.Query().Get("shardkey")
		io.WriteString(w, `{"error":4}`)
	}))
	defer editor.Close()
	f.svc.editorAddr = strings.TrimPrefix(editor.URL, "http://")
	f.svc.autosave(t.Context())
	want := map[string]string{one: "forcesave /command " + one, two: "forcesave /command " + two}
	if !reflect.DeepEqual(asked, want) {
		t.Errorf("asked = %v, want %v", asked, want)
	}
}

func TestOfficeConvertMakesANewCopy(t *testing.T) {
	f := newOfficeFixture(t)
	f.dav.Put("/alice/old.doc", []byte("old format"))
	f.dav.Put("/alice/old.docx", []byte("someone's work"))
	got, err := f.svc.convert(t.Context(), "alice", "alice/old.doc")
	if err != nil || got != "alice/old (2).docx" {
		t.Fatalf("convert = %q, %v", got, err)
	}
	for p, want := range map[string]string{"alice/old.doc": "old format", "alice/old.docx": "someone's work", got: "edited"} {
		if have := f.read("alice", p); have != want {
			t.Errorf("%s = %q, want %q", p, have, want)
		}
	}
	// The editor is told what to convert, signed, and can fetch the original.
	var signed map[string]any
	if err := office.Verify(officeKey, f.convert["token"].(string), &signed); err != nil {
		t.Fatal(err)
	}
	if signed["filetype"] != "doc" || signed["outputtype"] != "docx" {
		t.Errorf("asked for %v to %v", signed["filetype"], signed["outputtype"])
	}
	u, _ := url.Parse(signed["url"].(string))
	w := httptest.NewRecorder()
	f.svc.serveFile(w, httptest.NewRequest("GET", u.RequestURI(), nil))
	if w.Body.String() != "old format" {
		t.Errorf("the editor got %d %q", w.Code, w.Body)
	}
}

func TestOfficeConvertRefuses(t *testing.T) {
	f := newOfficeFixture(t)
	f.dav.Put("/alice/old.xls", []byte("x"))
	f.dav.Put("/alice/a.pdf", []byte("x"))
	if _, err := f.svc.convert(t.Context(), "bob", "alice/old.xls"); status(err) != 404 {
		t.Errorf("another person's file: %v", err)
	}
	if _, err := f.svc.convert(t.Context(), "alice", "alice/a.pdf"); status(err) != 400 {
		t.Errorf("pdf: %v", err)
	}
	f.refuses = true
	if _, err := f.svc.convert(t.Context(), "alice", "alice/old.xls"); status(err) != 422 {
		t.Errorf("a file the editor can't read: %v", err)
	}
	if have := f.read("alice", "alice/old.xlsx"); have != "(missing)" {
		t.Errorf("left behind %q", have)
	}
}
