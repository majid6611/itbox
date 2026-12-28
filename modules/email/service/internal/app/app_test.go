package app

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"it-platform/email/internal/dbx"
	"it-platform/email/internal/mailx"
	"it-platform/email/internal/secret"
)

// ---- real IMAP and SMTP servers, in this process, over TLS ----

func certificate(t *testing.T) (tls.Certificate, *x509.CertPool) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := x509.ParseCertificate(der)
	roots := x509.NewCertPool()
	roots.AddCert(parsed)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, roots
}

func listen(t *testing.T, cert tls.Certificate) (net.Listener, int) {
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatal(err)
	}
	return l, l.Addr().(*net.TCPAddr).Port
}

type sent struct {
	from string
	to   []string
	data []byte
}

type smtpBackend struct {
	mu     sync.Mutex
	sent   []sent
	refuse bool
}

func (b *smtpBackend) NewSession(*smtp.Conn) (smtp.Session, error) { return &smtpSession{b: b}, nil }

type smtpSession struct {
	b   *smtpBackend
	msg sent
}

func (s *smtpSession) AuthMechanisms() []string { return []string{sasl.Plain} }
func (s *smtpSession) Auth(string) (sasl.Server, error) {
	return sasl.NewPlainServer(func(_, user, password string) error {
		if password != "pw-"+user {
			return smtp.ErrAuthFailed
		}
		return nil
	}), nil
}
func (s *smtpSession) Mail(from string, _ *smtp.MailOptions) error { s.msg.from = from; return nil }
func (s *smtpSession) Rcpt(to string, _ *smtp.RcptOptions) error {
	s.msg.to = append(s.msg.to, to)
	return nil
}
func (s *smtpSession) Data(r io.Reader) error {
	if s.b.refuse {
		return &smtp.SMTPError{Code: 554, Message: "daily limit reached"}
	}
	s.msg.data, _ = io.ReadAll(r)
	s.b.mu.Lock()
	defer s.b.mu.Unlock()
	s.b.sent = append(s.b.sent, s.msg)
	return nil
}
func (s *smtpSession) Reset()        {}
func (s *smtpSession) Logout() error { return nil }

type mailServers struct {
	imapPort, smtpPort int
	mem                *imapmemserver.Server
	smtp               *smtpBackend
	users              map[string]*imapmemserver.User
	roots              *x509.CertPool
}

func startMail(t *testing.T) *mailServers {
	cert, roots := certificate(t)
	m := &mailServers{mem: imapmemserver.New(), smtp: &smtpBackend{}, users: map[string]*imapmemserver.User{}, roots: roots}
	imapListener, port := listen(t, cert)
	m.imapPort = port
	is := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return m.mem.NewSession(), nil, nil
		},
		Caps:         imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapIMAP4rev2: {}},
		InsecureAuth: true,
		Logger:       log.New(io.Discard, "", 0),
	})
	go is.Serve(imapListener)
	t.Cleanup(func() { is.Close() })
	smtpListener, port := listen(t, cert)
	m.smtpPort = port
	ss := smtp.NewServer(m.smtp)
	ss.Domain, ss.AllowInsecureAuth = "127.0.0.1", true
	ss.ErrorLog = log.New(io.Discard, "", 0)
	go ss.Serve(smtpListener)
	t.Cleanup(func() { ss.Close() })
	return m
}

func (m *mailServers) mailbox(t *testing.T, address string) *imapmemserver.User {
	u := imapmemserver.NewUser(address, "pw-"+address)
	for _, name := range []string{"INBOX", "Sent", "Drafts", "Trash", "Archive"} {
		if err := u.Create(name, nil); err != nil {
			t.Fatal(err)
		}
	}
	m.mem.AddUser(u)
	m.users[address] = u
	return u
}

type literal struct{ *bytes.Reader }

func (l literal) Size() int64 { return int64(l.Len()) }

func (m *mailServers) deliver(t *testing.T, address, folder, raw string) {
	_, err := m.users[address].Append(folder, literal{bytes.NewReader([]byte(raw))}, &imap.AppendOptions{Time: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
}

func letter(subject, body string) string {
	return "From: Zoe <zoe@other.test>\r\nTo: ann@acme.test\r\nSubject: " + subject +
		"\r\nMessage-ID: <" + strings.ReplaceAll(subject, " ", "-") + "@other.test>\r\nDate: " +
		time.Now().Format(time.RFC1123Z) + "\r\n\r\n" + body
}

// ---- the module over a real database ----

type fixture struct {
	t    *testing.T
	a    *App
	db   *pgxpool.Pool
	api  *httptest.Server
	mail *mailServers
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := t.Context()
	schema := fmt.Sprintf("t%d", time.Now().UnixNano())
	owner, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		owner.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		owner.Close(context.Background())
	})
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	// What the platform owns.
	if _, err := db.Exec(ctx, `
		CREATE TABLE admin_users (id serial primary key, email text);
		CREATE TABLE sessions (token text, admin_user_id int, expires_at timestamptz);
		CREATE TABLE employee_sessions (token text, username text, expires_at timestamptz);
		CREATE TABLE disabled_users (username text);
		CREATE FUNCTION itp_admin_email(t text) RETURNS SETOF text LANGUAGE sql SET search_path FROM CURRENT AS
			'SELECT a.email FROM sessions s JOIN admin_users a ON a.id = s.admin_user_id WHERE s.token = t AND s.expires_at > now()';
		CREATE FUNCTION itp_employee_username(t text) RETURNS SETOF text LANGUAGE sql SET search_path FROM CURRENT AS
			'SELECT lower(s.username) FROM employee_sessions s WHERE s.token = t AND s.expires_at > now() AND NOT EXISTS (SELECT FROM disabled_users d WHERE lower(d.username) = lower(s.username))';
		INSERT INTO admin_users (email) VALUES ('boss@example.test');
		INSERT INTO sessions VALUES ('boss', 1, now() + interval '1 hour');
		INSERT INTO employee_sessions SELECT u, u, now() + interval '1 hour' FROM unnest(ARRAY['ann','ben']) u;
	`); err != nil {
		t.Fatal(err)
	}
	if err := dbx.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	box, err := secret.Load(filepath.Join(t.TempDir(), "key"))
	if err != nil {
		t.Fatal(err)
	}
	mail := startMail(t)
	f := &fixture{t: t, db: db, mail: mail}
	f.a = &App{
		DB: db, Box: box, Dir: t.TempDir(), Mail: mailx.Dialer{TLS: &tls.Config{RootCAs: mail.roots}},
		People: func(context.Context) ([]string, error) { return []string{"ann", "ben"}, nil },
		API:    http.DefaultClient,
	}
	f.api = httptest.NewServer(f.a.Handler())
	t.Cleanup(f.api.Close)
	return f
}

// call sends a request as an employee, or as "boss", the platform admin.
func (f *fixture) call(who, method, path, body string) (int, []byte) {
	f.t.Helper()
	req, _ := http.NewRequest(method, f.api.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	name := "itp_employee_session"
	if who == "boss" {
		name = "itp_session"
	}
	req.AddCookie(&http.Cookie{Name: name, Value: who})
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, out
}

func (f *fixture) ok(who, method, path, body string, into any) {
	f.t.Helper()
	code, out := f.call(who, method, path, body)
	if code != 200 && code != 204 {
		f.t.Fatalf("%s %s: %d %s", method, path, code, out)
	}
	if into != nil {
		if err := json.Unmarshal(out, into); err != nil {
			f.t.Fatalf("%s %s: %v: %s", method, path, err, out)
		}
	}
}

func (f *fixture) settings() string {
	return fmt.Sprintf(`{"provider":"other","imap":{"host":"127.0.0.1","port":%d,"security":"tls"},"smtp":{"host":"127.0.0.1","port":%d,"security":"tls"}}`,
		f.mail.imapPort, f.mail.smtpPort)
}

// connected sets up the provider and ann's mailbox.
func connected(t *testing.T) (*fixture, int64) {
	f := newFixture(t)
	f.ok("boss", "PUT", "/api/email/settings", f.settings(), nil)
	f.mail.mailbox(t, "ann@acme.test")
	var out struct{ ID int64 }
	f.ok("ann", "POST", "/api/portal/email/accounts", `{"address":"Ann@Acme.test","password":"pw-ann@acme.test","name":"Ann"}`, &out)
	return f, out.ID
}

func (f *fixture) sync(account int64) {
	f.t.Helper()
	if err := f.a.Sync(f.t.Context(), account); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) folder(account int64, name string) int64 {
	f.t.Helper()
	var id int64
	if err := f.db.QueryRow(f.t.Context(), `SELECT id FROM mail_folders WHERE account_id = $1 AND name = $2`, account, name).Scan(&id); err != nil {
		f.t.Fatalf("folder %s: %v", name, err)
	}
	return id
}

type listed struct {
	Messages []summary
	More     bool
}

func (f *fixture) in(account int64, name string) []summary {
	f.t.Helper()
	var out listed
	f.ok("ann", "GET", fmt.Sprintf("/api/portal/email/messages?folder=%d", f.folder(account, name)), "", &out)
	return out.Messages
}

func subjects(list []summary) string {
	s := make([]string, len(list))
	for i, m := range list {
		s[i] = m.Subject
	}
	return strings.Join(s, "|")
}

func TestReadSearchAndFiles(t *testing.T) {
	f, acc := connected(t)
	f.mail.deliver(t, "ann@acme.test", "INBOX", letter("Invoice March", "Total due: 450 EUR"))
	f.mail.deliver(t, "ann@acme.test", "INBOX", "Content-Type: multipart/mixed; boundary=z\r\nSubject: Menu\r\n\r\n--z\r\nContent-Type: text/plain\r\n\r\nattached\r\n--z\r\nContent-Type: application/pdf\r\nContent-Disposition: attachment; filename=menu.pdf\r\n\r\nPDFDATA\r\n--z--\r\n")
	// Broken mail must not stop the rest.
	f.mail.deliver(t, "ann@acme.test", "INBOX", "Subject: odd\x00\r\nContent-Type: text/plain; charset=x-nonsense\r\n\r\nbody\xff")
	f.sync(acc)
	inbox := f.in(acc, "INBOX")
	if len(inbox) != 3 {
		t.Fatalf("inbox: %s", subjects(inbox))
	}
	for query, want := range map[string]string{"invo": "Invoice March", "zoe@other": "Invoice March", "450 eur": "Invoice March", "nothing-like-this": "", "' | & !": ""} {
		var out listed
		f.ok("ann", "GET", "/api/portal/email/messages?q="+strings.NewReplacer(" ", "+", "|", "%7C", "&", "%26").Replace(query), "", &out)
		if subjects(out.Messages) != want {
			t.Errorf("search %q: %q, want %q", query, subjects(out.Messages), want)
		}
	}
	var menu summary
	for _, m := range inbox {
		if m.Subject == "Menu" {
			menu = m
		}
	}
	var full struct {
		Text  string
		Files []fileOut
	}
	url := fmt.Sprintf("/api/portal/email/messages/%d", menu.ID)
	f.ok("ann", "GET", url, "", &full)
	if full.Text != "attached" || len(full.Files) != 1 || !menu.HasFiles {
		t.Fatalf("%+v", full)
	}
	if code, out := f.call("ann", "GET", url+"/files/0", ""); code != 200 || string(out) != "PDFDATA" {
		t.Fatalf("file: %d %q", code, out)
	}
	// The folder role and unread count.
	var folders []folderOut
	f.ok("ann", "GET", fmt.Sprintf("/api/portal/email/accounts/%d/folders", acc), "", &folders)
	if folders[0].Role != "inbox" || folders[0].Unread != 3 {
		t.Fatalf("folders: %+v", folders)
	}
}

func TestNobodyElseCanReach(t *testing.T) {
	f, acc := connected(t)
	f.mail.deliver(t, "ann@acme.test", "INBOX", letter("Secret", "for ann"))
	f.sync(acc)
	m := f.in(acc, "INBOX")[0]
	url := fmt.Sprintf("/api/portal/email/messages/%d", m.ID)
	for _, c := range [][3]string{
		{"GET", url, ""}, {"GET", url + "/files/0", ""}, {"PATCH", url, `{"seen":true}`}, {"DELETE", url, ""},
		{"POST", url + "/move", fmt.Sprintf(`{"folder":%d}`, f.folder(acc, "Trash"))},
		{"GET", fmt.Sprintf("/api/portal/email/accounts/%d/folders", acc), ""},
		{"DELETE", fmt.Sprintf("/api/portal/email/accounts/%d", acc), ""},
		{"POST", "/api/portal/email/send", fmt.Sprintf(`{"account":%d,"to":"x@y.test"}`, acc)},
	} {
		if code, out := f.call("ben", c[0], c[1], c[2]); code != 404 {
			t.Errorf("ben %s %s: %d %s", c[0], c[1], code, out)
		}
	}
	var out listed
	f.ok("ben", "GET", fmt.Sprintf("/api/portal/email/messages?folder=%d", m.FolderID), "", &out)
	f.ok("ben", "GET", "/api/portal/email/messages?q=secret", "", &out)
	if len(out.Messages) != 0 {
		t.Fatal("ben searched ann's mail")
	}
	// The admin's pages show who is connected, never mail or passwords.
	_, page := f.call("boss", "GET", "/api/email/settings", "")
	if !bytes.Contains(page, []byte("ann@acme.test")) || bytes.Contains(page, []byte("pw-ann")) || bytes.Contains(page, []byte("Secret")) {
		t.Fatalf("admin page: %s", page)
	}
	if code, _ := f.call("ann", "GET", "/api/email/settings", ""); code != 401 {
		t.Fatal("an employee reached the admin page")
	}
	var stored string
	f.db.QueryRow(t.Context(), `SELECT password FROM mail_accounts`).Scan(&stored)
	if stored == "" || strings.Contains(stored, "pw-") {
		t.Fatalf("password stored as %q", stored)
	}
}

func TestChangesReachTheProviderAndBack(t *testing.T) {
	f, acc := connected(t)
	f.mail.deliver(t, "ann@acme.test", "INBOX", letter("One", "1"))
	f.mail.deliver(t, "ann@acme.test", "INBOX", letter("Two", "2"))
	f.sync(acc)
	find := func(folder, subject string) summary {
		for _, m := range f.in(acc, folder) {
			if m.Subject == subject {
				return m
			}
		}
		t.Fatalf("%s not in %s", subject, folder)
		return summary{}
	}
	url := func(m summary) string { return fmt.Sprintf("/api/portal/email/messages/%d", m.ID) }
	f.ok("ann", "PATCH", url(find("INBOX", "One")), `{"seen":true,"flagged":true}`, nil)
	f.sync(acc)
	if m := find("INBOX", "One"); !m.Seen || !m.Flagged {
		t.Fatalf("flags: %+v", m)
	}
	f.ok("ann", "POST", url(find("INBOX", "One"))+"/move", fmt.Sprintf(`{"folder":%d}`, f.folder(acc, "Archive")), nil)
	f.ok("ann", "DELETE", url(find("INBOX", "Two")), "", nil)
	f.sync(acc)
	if subjects(f.in(acc, "INBOX")) != "" || subjects(f.in(acc, "Archive")) != "One" || subjects(f.in(acc, "Trash")) != "Two" {
		t.Fatalf("after moving: %q %q %q", subjects(f.in(acc, "INBOX")), subjects(f.in(acc, "Archive")), subjects(f.in(acc, "Trash")))
	}
	f.ok("ann", "DELETE", url(find("Trash", "Two")), "", nil)
	f.sync(acc)
	if subjects(f.in(acc, "Trash")) != "" {
		t.Fatal("still there after deleting from Trash")
	}
}

func TestSendReplyForwardAndDraft(t *testing.T) {
	f, acc := connected(t)
	f.mail.deliver(t, "ann@acme.test", "INBOX", "Content-Type: multipart/mixed; boundary=z\r\nSubject: Q\r\nFrom: zoe@other.test\r\nMessage-ID: <q@other.test>\r\n\r\n--z\r\nContent-Type: text/plain\r\n\r\nquestion\r\n--z\r\nContent-Disposition: attachment; filename=a.txt\r\n\r\nAAA\r\n--z--\r\n")
	f.sync(acc)
	q := f.in(acc, "INBOX")[0]

	f.ok("ann", "POST", "/api/portal/email/send", fmt.Sprintf(`{"account":%d,"to":"Zoe <zoe@other.test>","bcc":"boss@acme.test","subject":"Re: Q","text":"answer","reply_to":%d,"files":[{"name":"n.txt","type":"text/plain","data":"aGk="}]}`, acc, q.ID), nil)
	got := f.mail.smtp.sent[0]
	m, _ := mailx.Parse(bytes.NewReader(got.data))
	if got.from != "ann@acme.test" || strings.Join(got.to, ",") != "zoe@other.test,boss@acme.test" || m.InReplyTo != "q@other.test" ||
		m.From.Name != "Ann" || len(m.Files) != 1 || string(m.Files[0].Data) != "hi" || bytes.Contains(got.data, []byte("boss@acme.test")) {
		t.Fatalf("sent: %s %v %+v", got.from, got.to, m)
	}
	f.sync(acc)
	if subjects(f.in(acc, "Sent")) != "Re: Q" || !f.in(acc, "INBOX")[0].Answered {
		t.Fatalf("sent copy %q answered %v", subjects(f.in(acc, "Sent")), f.in(acc, "INBOX")[0].Answered)
	}

	// Forward keeps the chosen attachment.
	f.ok("ann", "POST", "/api/portal/email/send", fmt.Sprintf(`{"account":%d,"to":"lee@other.test","subject":"Fwd: Q","forward_of":%d,"keep":[0]}`, acc, q.ID), nil)
	m, _ = mailx.Parse(bytes.NewReader(f.mail.smtp.sent[1].data))
	if len(m.Files) != 1 || m.Files[0].Name != "a.txt" {
		t.Fatalf("forward: %+v", m.Files)
	}

	// A draft is saved, edited, then sent; only the latest version exists.
	f.ok("ann", "POST", "/api/portal/email/send", fmt.Sprintf(`{"account":%d,"subject":"Plan","text":"v1","draft":true}`, acc), nil)
	f.sync(acc)
	draft := f.in(acc, "Drafts")[0]
	f.ok("ann", "POST", "/api/portal/email/send", fmt.Sprintf(`{"account":%d,"subject":"Plan","text":"v2","bcc":"b@c.test","draft":true,"draft_id":%d}`, acc, draft.ID), nil)
	f.sync(acc)
	drafts := f.in(acc, "Drafts")
	if len(drafts) != 1 || drafts[0].Snippet != "v2" {
		t.Fatalf("drafts: %+v", drafts)
	}
	f.ok("ann", "POST", "/api/portal/email/send", fmt.Sprintf(`{"account":%d,"to":"lee@other.test","subject":"Plan","text":"v2","draft_id":%d}`, acc, drafts[0].ID), nil)
	f.sync(acc)
	if len(f.in(acc, "Drafts")) != 0 {
		t.Fatal("the draft stayed after sending")
	}

	// A refusal is told in the provider's words, and nothing is filed as sent.
	before := len(f.in(acc, "Sent"))
	f.mail.smtp.refuse = true
	code, out := f.call("ann", "POST", "/api/portal/email/send", fmt.Sprintf(`{"account":%d,"to":"lee@other.test","subject":"No","text":"x"}`, acc))
	f.sync(acc)
	if code != 502 || !bytes.Contains(out, []byte("daily limit reached")) || len(f.in(acc, "Sent")) != before {
		t.Fatalf("refusal: %d %s", code, out)
	}
	for body, want := range map[string]int{
		`{"account":%d,"subject":"nobody"}`:                                  400,
		`{"account":%d,"to":"not an address"}`:                               400,
		`{"account":%d,"to":"a@b.test","keep":[0]}`:                          404,
		`{"account":%d,"to":"a@b.test","draft_id":` + fmt.Sprint(q.ID) + `}`: 404,
	} {
		if code, out := f.call("ann", "POST", "/api/portal/email/send", fmt.Sprintf(body, acc)); code != want {
			t.Errorf("%s: %d %s", body, code, out)
		}
	}
}

func TestSyncFollowsTheServer(t *testing.T) {
	f, acc := connected(t)
	f.mail.deliver(t, "ann@acme.test", "INBOX", letter("Old", "x"))
	f.sync(acc)
	old := f.in(acc, "INBOX")[0]
	if _, err := os.Stat(f.a.path(acc, old.ID)); err != nil {
		t.Fatal("no local copy")
	}
	// The folder is made again: same numbers, different mail (UIDVALIDITY).
	u := f.mail.users["ann@acme.test"]
	if err := u.Delete("INBOX"); err != nil {
		t.Fatal(err)
	}
	if err := u.Create("INBOX", nil); err != nil {
		t.Fatal(err)
	}
	f.mail.deliver(t, "ann@acme.test", "INBOX", letter("New", "y"))
	// Changing something from the old listing must not hit the new mail.
	if code, out := f.call("ann", "DELETE", fmt.Sprintf("/api/portal/email/messages/%d", old.ID), ""); code != 409 {
		t.Fatalf("stale delete: %d %s", code, out)
	}
	f.sync(acc)
	if got := subjects(f.in(acc, "INBOX")); got != "New" {
		t.Fatalf("got %q", got)
	}
	if _, err := os.Stat(f.a.path(acc, old.ID)); err == nil {
		t.Fatal("old copy stayed")
	}
	// Removing the account leaves nothing behind.
	f.ok("ann", "DELETE", fmt.Sprintf("/api/portal/email/accounts/%d", acc), "", nil)
	var n int
	f.db.QueryRow(t.Context(), `SELECT count(*) FROM mail_messages`).Scan(&n)
	if _, err := os.Stat(filepath.Join(f.a.Dir, fmt.Sprint(acc))); n != 0 || err == nil {
		t.Fatalf("left behind: %d rows, %v", n, err)
	}
}

func TestPasswordsAndServers(t *testing.T) {
	f, acc := connected(t)
	if code, _ := f.call("ann", "POST", "/api/portal/email/accounts", `{"address":"ann@acme.test","password":"wrong"}`); code != 400 {
		t.Fatalf("wrong password: %d", code)
	}
	// A password changed at the provider: marked once, never retried.
	f.db.Exec(t.Context(), `UPDATE mail_accounts SET password = $1`, f.a.Box.Seal("stale", "ann"))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	f.a.follow(ctx, acc, &worker{kick: make(chan struct{})})
	var problem string
	f.db.QueryRow(t.Context(), `SELECT problem FROM mail_accounts`).Scan(&problem)
	if ctx.Err() != nil || problem != "password" {
		t.Fatalf("problem %q, %v", problem, ctx.Err())
	}
	f.ok("ann", "PUT", fmt.Sprintf("/api/portal/email/accounts/%d", acc), `{"password":"pw-ann@acme.test","name":"Ann"}`, nil)
	f.sync(acc)
	// Pointing at other servers must not send saved passwords there.
	f.ok("boss", "PUT", "/api/email/settings", strings.Replace(f.settings(), "127.0.0.1", "localhost", 1), nil)
	var password string
	f.db.QueryRow(t.Context(), `SELECT password, problem FROM mail_accounts`).Scan(&password, &problem)
	if password != "" || problem != "password" {
		t.Fatalf("kept %q %q", password, problem)
	}
	for _, body := range []string{
		`{"provider":"nope"}`,
		`{"provider":"other","imap":{"host":"a/b","port":993,"security":"tls"},"smtp":{"host":"x","port":465,"security":"tls"}}`,
		`{"provider":"other","imap":{"host":"x","port":143,"security":"none"},"smtp":{"host":"x","port":465,"security":"tls"}}`,
		`{"provider":"migadu","api_url":"http://insecure.test","imap":{"host":"x","port":993,"security":"tls"},"smtp":{"host":"x","port":465,"security":"tls"}}`,
	} {
		if code, _ := f.call("boss", "PUT", "/api/email/settings", body); code != 400 {
			t.Errorf("accepted %s", body)
		}
	}
	// A form on another page can't act: it can't say it sends JSON.
	req, _ := http.NewRequest("POST", f.api.URL+"/api/portal/email/send", strings.NewReader("x=1"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "itp_employee_session", Value: "ann"})
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != 415 {
		t.Fatal(res.StatusCode, err)
	}
}

func TestNewMailArrivesByItself(t *testing.T) {
	f, acc := connected(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { f.a.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	wait := func(n int) {
		for range 100 {
			var got int
			f.db.QueryRow(t.Context(), `SELECT count(*) FROM mail_messages`).Scan(&got)
			if got == n {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("never saw %d messages", n)
	}
	f.mail.deliver(t, "ann@acme.test", "INBOX", letter("First", "x"))
	f.a.kick(acc)
	wait(1)
	time.Sleep(500 * time.Millisecond) // waiting in IDLE now
	f.mail.deliver(t, "ann@acme.test", "INBOX", letter("Second", "y"))
	wait(2)
}
