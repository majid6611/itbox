package app

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/jackc/pgx/v5"

	"it-platform/email/internal/mailx"
)

type folderOut struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Role   string `json:"role"`
	Unread int    `json:"unread"`
}

func (a *App) folders(r *http.Request, user string) (any, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	if _, err := a.owned(r.Context(), user, id); err != nil {
		return nil, err
	}
	rows, err := a.DB.Query(r.Context(), `
		SELECT f.id, f.name, f.role, count(m.id) FILTER (WHERE NOT m.seen)
		FROM mail_folders f LEFT JOIN mail_messages m ON m.folder_id = f.id
		WHERE f.account_id = $1 GROUP BY f.id
		ORDER BY array_position(ARRAY['inbox','drafts','sent','archive','junk','trash'], f.role), lower(f.name)`, id)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[folderOut])
	if out == nil {
		out = []folderOut{}
	}
	return out, err
}

type summary struct {
	ID        int64     `json:"id"`
	AccountID int64     `json:"account_id"`
	FolderID  int64     `json:"folder_id"`
	Subject   string    `json:"subject"`
	FromName  string    `json:"from_name"`
	FromAddr  string    `json:"from_addr"`
	To        string    `json:"to"`
	Date      time.Time `json:"date"`
	Seen      bool      `json:"seen"`
	Flagged   bool      `json:"flagged"`
	Answered  bool      `json:"answered"`
	HasFiles  bool      `json:"has_files"`
	Snippet   string    `json:"snippet"`
}

const summaryColumns = `m.id, f.account_id, m.folder_id, m.subject, m.from_name, m.from_addr, m.to_addrs, m.sent_at, m.seen, m.flagged, m.answered, m.has_files, m.snippet`

// mine joins a message to its owner; every message query goes through it.
const mine = ` FROM mail_messages m JOIN mail_folders f ON f.id = m.folder_id JOIN mail_accounts a ON a.id = f.account_id `

const pageSize = 50

// prefixQuery turns what was typed into a search for words starting with each
// of its words: all of them, or with any, at least one.
func prefixQuery(q string, any bool) string {
	words := strings.FieldsFunc(strings.ToLower(q), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.Is(unicode.Mn, r)
	})
	if len(words) > 20 {
		words = words[:20]
	}
	for i := range words {
		words[i] = "'" + words[i] + "':*"
	}
	op := " & "
	if any {
		op = " | "
	}
	return strings.Join(words, op)
}

// list shows a folder, or searches one account (or all the person's).
func (a *App) list(r *http.Request, user string) (any, error) {
	q := r.URL.Query()
	number := func(name string) int64 {
		n, _ := strconv.ParseInt(q.Get(name), 10, 64)
		return n
	}
	where := []string{"a.username = $1"}
	args := []any{user}
	add := func(clause string, v any) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(clause, "?", "$"+strconv.Itoa(len(args))))
	}
	if n := number("account"); n > 0 {
		add("a.id = ?", n)
	}
	folder := number("folder")
	if folder > 0 {
		add("f.id = ?", folder)
	}
	if text := q.Get("q"); text != "" {
		query := prefixQuery(text, q.Get("match") == "any")
		if query == "" {
			return map[string]any{"messages": []summary{}, "more": false}, nil
		}
		add("m.search @@ to_tsquery('simple', ?)", query)
		if folder == 0 {
			where = append(where, "f.role NOT IN ('trash', 'junk')")
		}
	} else if folder == 0 {
		return nil, bad("Choose a folder.")
	}
	if n := number("before"); n > 0 {
		add("(m.sent_at, m.id) < (SELECT sent_at, id FROM mail_messages WHERE id = ?)", n)
	}
	rows, err := a.DB.Query(r.Context(), `SELECT `+summaryColumns+mine+`WHERE `+strings.Join(where, " AND ")+
		` ORDER BY m.sent_at DESC, m.id DESC LIMIT `+strconv.Itoa(pageSize+1), args...)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[summary])
	if err != nil {
		return nil, err
	}
	more := len(out) > pageSize
	if more {
		out = out[:pageSize]
	}
	if out == nil {
		out = []summary{}
	}
	return map[string]any{"messages": out, "more": more}, nil
}

// stored is one of the person's messages and where it sits at the provider.
type stored struct {
	summary
	uid         imap.UID
	folder      string
	role        string
	uidvalidity uint32
	messageID   string
	refs        string
}

func (a *App) owns(ctx context.Context, user string, id int64) (stored, error) {
	var v stored
	var uid, validity int64
	err := a.DB.QueryRow(ctx, `SELECT `+summaryColumns+`, m.uid, f.name, f.role, f.uidvalidity, m.message_id, m.refs`+mine+
		`WHERE m.id = $1 AND a.username = $2`, id, user).Scan(&v.ID, &v.AccountID, &v.FolderID, &v.Subject, &v.FromName, &v.FromAddr,
		&v.To, &v.Date, &v.Seen, &v.Flagged, &v.Answered, &v.HasFiles, &v.Snippet, &uid, &v.folder, &v.role, &validity, &v.messageID, &v.refs)
	v.uid, v.uidvalidity = imap.UID(uid), uint32(validity)
	return v, found(err)
}

func (a *App) ownedMessage(r *http.Request, user string) (stored, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return stored{}, err
	}
	return a.owns(r.Context(), user, id)
}

// onServer runs fn with the message's folder selected, after checking the
// server still numbers it as we do.
func (a *App) onServer(ctx context.Context, m stored, write bool, fn func(*imapclient.Client) error) error {
	_, c, err := a.open(ctx, m.AccountID, nil)
	if err != nil {
		return err
	}
	defer c.Close()
	sel, err := c.Select(m.folder, &imap.SelectOptions{ReadOnly: !write}).Wait()
	if err != nil {
		return err
	}
	if sel.UIDValidity != m.uidvalidity {
		a.kick(m.AccountID)
		return refuse(http.StatusConflict, "This folder changed at your provider. Try again in a moment.")
	}
	if err := fn(c); err != nil {
		return err
	}
	return c.Logout().Wait()
}

// original is the whole message: the local copy, or from the provider.
func (a *App) original(ctx context.Context, m stored) (*mailx.Message, error) {
	raw, err := os.ReadFile(a.path(m.AccountID, m.ID))
	if err != nil {
		var buf bytes.Buffer
		if err := a.onServer(ctx, m, false, func(c *imapclient.Client) error { return fetch(c, m.uid, false, &buf) }); err != nil {
			return nil, err
		}
		raw = buf.Bytes()
	}
	return mailx.Parse(bytes.NewReader(raw))
}

type fileOut struct {
	N    int    `json:"n"`
	Name string `json:"name"`
	Type string `json:"type"`
	Size int    `json:"size"`
}

func (a *App) message(r *http.Request, user string) (any, error) {
	m, err := a.ownedMessage(r, user)
	if err != nil {
		return nil, err
	}
	full, err := a.original(r.Context(), m)
	if err != nil {
		return nil, err
	}
	files := []fileOut{}
	for i, f := range full.Files {
		files = append(files, fileOut{i, f.Name, f.Type, len(f.Data)})
	}
	return struct {
		summary
		Role  string          `json:"role"`
		From  mailx.Address   `json:"from"`
		ToAll []mailx.Address `json:"to_list"`
		Cc    []mailx.Address `json:"cc_list"`
		Bcc   []mailx.Address `json:"bcc_list"`
		Text  string          `json:"text"`
		HTML  string          `json:"html"`
		Files []fileOut       `json:"files"`
	}{m.summary, m.role, full.From, full.To, full.Cc, full.Bcc, full.Text, full.HTML, files}, nil
}

func (a *App) file(r *http.Request, user string) (any, error) {
	m, err := a.ownedMessage(r, user)
	if err != nil {
		return nil, err
	}
	full, err := a.original(r.Context(), m)
	if err != nil {
		return nil, err
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 0 || n >= len(full.Files) {
		return nil, errNotFound
	}
	return download{full.Files[n].Name, full.Files[n].Data}, nil
}

func store(c *imapclient.Client, uid imap.UID, on bool, flag imap.Flag) error {
	op := imap.StoreFlagsAdd
	if !on {
		op = imap.StoreFlagsDel
	}
	return c.Store(imap.UIDSetNum(uid), &imap.StoreFlags{Op: op, Silent: true, Flags: []imap.Flag{flag}}, nil).Close()
}

func (a *App) mark(r *http.Request, user string) (any, error) {
	m, err := a.ownedMessage(r, user)
	if err != nil {
		return nil, err
	}
	var in struct {
		Seen    *bool `json:"seen"`
		Flagged *bool `json:"flagged"`
	}
	if err := read(r, &in); err != nil {
		return nil, err
	}
	err = a.onServer(r.Context(), m, true, func(c *imapclient.Client) error {
		if in.Seen != nil {
			if err := store(c, m.uid, *in.Seen, imap.FlagSeen); err != nil {
				return err
			}
		}
		if in.Flagged != nil {
			return store(c, m.uid, *in.Flagged, imap.FlagFlagged)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	_, err = a.DB.Exec(r.Context(), `UPDATE mail_messages SET seen = coalesce($2, seen), flagged = coalesce($3, flagged) WHERE id = $1`, m.ID, in.Seen, in.Flagged)
	return nil, err
}

// gone drops the local copy of a message that left its folder.
func (a *App) gone(ctx context.Context, m stored) error {
	if _, err := a.DB.Exec(ctx, `DELETE FROM mail_messages WHERE id = $1`, m.ID); err != nil {
		return err
	}
	a.removeFiles(m.AccountID, []int64{m.ID})
	a.kick(m.AccountID)
	return nil
}

func (a *App) move(r *http.Request, user string) (any, error) {
	m, err := a.ownedMessage(r, user)
	if err != nil {
		return nil, err
	}
	var in struct {
		Folder int64 `json:"folder"`
	}
	if err := read(r, &in); err != nil {
		return nil, err
	}
	var to string
	if err := a.DB.QueryRow(r.Context(), `SELECT name FROM mail_folders WHERE id = $1 AND account_id = $2`, in.Folder, m.AccountID).Scan(&to); err != nil {
		return nil, found(err)
	}
	if in.Folder == m.FolderID {
		return nil, nil
	}
	if err := a.onServer(r.Context(), m, true, func(c *imapclient.Client) error {
		_, err := c.Move(imap.UIDSetNum(m.uid), to).Wait()
		return err
	}); err != nil {
		return nil, err
	}
	return nil, a.gone(r.Context(), m)
}

// folderFor is the account's folder with that role.
func (a *App) folderFor(ctx context.Context, accountID int64, role string) (string, error) {
	var name string
	err := a.DB.QueryRow(ctx, `SELECT name FROM mail_folders WHERE account_id = $1 AND role = $2 ORDER BY id LIMIT 1`, accountID, role).Scan(&name)
	if err == pgx.ErrNoRows {
		return "", nil
	}
	return name, err
}

// remove deletes a message for good.
func remove(c *imapclient.Client, uid imap.UID) error {
	if err := store(c, uid, true, imap.FlagDeleted); err != nil {
		return err
	}
	// Without UIDPLUS, expunging would also remove what others flagged; the
	// message stays flagged as deleted, which mail apps hide.
	if c.Caps().Has(imap.CapUIDPlus) || c.Caps().Has(imap.CapIMAP4rev2) {
		return c.UIDExpunge(imap.UIDSetNum(uid)).Close()
	}
	return nil
}

// delete moves to Trash; from Trash it deletes for good.
func (a *App) delete(r *http.Request, user string) (any, error) {
	m, err := a.ownedMessage(r, user)
	if err != nil {
		return nil, err
	}
	trash, err := a.folderFor(r.Context(), m.AccountID, "trash")
	if err != nil {
		return nil, err
	}
	if err := a.onServer(r.Context(), m, true, func(c *imapclient.Client) error {
		if m.role == "trash" {
			return remove(c, m.uid)
		}
		if trash == "" {
			trash = "Trash"
			if err := c.Create(trash, nil).Wait(); err != nil {
				return err
			}
		}
		_, err := c.Move(imap.UIDSetNum(m.uid), trash).Wait()
		return err
	}); err != nil {
		return nil, err
	}
	return nil, a.gone(r.Context(), m)
}
