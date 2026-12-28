package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/jackc/pgx/v5"

	"it-platform/email/internal/dbx"
	"it-platform/email/internal/mailx"
)

const (
	maxStored = 20 << 20 // a bigger message is fetched when opened
	maxBody   = 100_000  // characters kept for search and the AI
)

type worker struct {
	cancel context.CancelFunc
	kick   chan struct{}
}

func (a *App) lock(id int64) *sync.Mutex {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.syncing == nil {
		a.syncing = map[int64]*sync.Mutex{}
	}
	if a.syncing[id] == nil {
		a.syncing[id] = &sync.Mutex{}
	}
	return a.syncing[id]
}

// kick makes an account copy its mail now.
func (a *App) kick(id int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if w := a.workers[id]; w != nil {
		select {
		case w.kick <- struct{}{}:
		default:
		}
	}
}

func (a *App) stop(id int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if w := a.workers[id]; w != nil {
		w.cancel()
		delete(a.workers, id)
	}
}

func (a *App) stopAll() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for id, w := range a.workers {
		w.cancel()
		delete(a.workers, id)
	}
}

// Run keeps one connection per working account until ctx ends.
func (a *App) Run(ctx context.Context) {
	for ctx.Err() == nil {
		if err := a.reconcile(ctx); err != nil && ctx.Err() == nil {
			dbx.SystemLog("error", "start syncing: %v", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(10 * time.Second):
		}
	}
	a.stopAll()
}

func (a *App) reconcile(ctx context.Context) error {
	rows, err := a.DB.Query(ctx, `SELECT id FROM mail_accounts m WHERE problem = '' AND NOT EXISTS
		(SELECT FROM disabled_users d WHERE lower(d.username) = m.username)`)
	if err != nil {
		return err
	}
	want, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	// Folders of accounts that are gone, e.g. removed with their user.
	if err := a.sweep(ctx); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.workers == nil {
		a.workers = map[int64]*worker{}
	}
	for id, w := range a.workers {
		if !slices.Contains(want, id) {
			w.cancel()
			delete(a.workers, id)
		}
	}
	for _, id := range want {
		if a.workers[id] == nil {
			wctx, cancel := context.WithCancel(ctx)
			w := &worker{cancel: cancel, kick: make(chan struct{}, 1)}
			a.workers[id] = w
			go a.follow(wctx, id, w)
		}
	}
	return nil
}

func (a *App) sweep(ctx context.Context) error {
	entries, err := os.ReadDir(a.Dir)
	if err != nil {
		return nil // nothing stored yet
	}
	rows, err := a.DB.Query(ctx, `SELECT id::text FROM mail_accounts`)
	if err != nil {
		return err
	}
	have, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() && !slices.Contains(have, e.Name()) {
			if err := os.RemoveAll(filepath.Join(a.Dir, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// orphans removes copies with no row, as left behind when the database is
// restored from a backup (which holds no mail).
func (a *App) orphans(ctx context.Context, id int64) error {
	l := a.lock(id)
	l.Lock()
	defer l.Unlock()
	dir := filepath.Join(a.Dir, strconv.FormatInt(id, 10))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil // nothing stored yet
	}
	rows, err := a.DB.Query(ctx, `SELECT m.id || '.eml' FROM mail_messages m JOIN mail_folders f ON f.id = m.folder_id WHERE f.account_id = $1`, id)
	if err != nil {
		return err
	}
	have, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	keep := make(map[string]bool, len(have))
	for _, name := range have {
		keep[name] = true
	}
	for _, e := range entries {
		if !keep[e.Name()] {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
	return nil
}

func (a *App) follow(ctx context.Context, id int64, w *worker) {
	wait := 30 * time.Second
	for ctx.Err() == nil {
		started := time.Now()
		err := a.session(ctx, id, w.kick)
		if errors.Is(err, mailx.ErrPassword) {
			// Never retried: repeated failures get an account blocked.
			if _, err := a.DB.Exec(ctx, `UPDATE mail_accounts SET problem = 'password' WHERE id = $1`, id); err != nil {
				dbx.SystemLog("error", "account %d: %v", id, err)
			}
			return
		}
		if ctx.Err() != nil {
			return
		}
		dbx.SystemLog("warn", "account %d: %v", id, err)
		if time.Since(started) > 10*time.Minute {
			wait = 30 * time.Second
		}
		select {
		case <-ctx.Done():
		case <-w.kick:
		case <-time.After(wait):
		}
		wait = min(2*wait, 15*time.Minute)
	}
}

func (a *App) open(ctx context.Context, id int64, handler *imapclient.UnilateralDataHandler) (account, *imapclient.Client, error) {
	rows, err := a.accounts(ctx, `WHERE id = $1`, id)
	if err != nil || len(rows) == 0 {
		return account{}, nil, errors.Join(errNotFound, err)
	}
	l, err := a.login(ctx, rows[0])
	if err != nil {
		return account{}, nil, err
	}
	c, err := a.Mail.IMAP(ctx, l, handler)
	return rows[0], c, err
}

// session holds one connection: copy what changed, then wait to be told of
// new mail (IMAP IDLE), and again.
func (a *App) session(ctx context.Context, id int64, kick <-chan struct{}) error {
	news := make(chan struct{}, 1)
	_, c, err := a.open(ctx, id, &imapclient.UnilateralDataHandler{
		Mailbox: func(*imapclient.UnilateralDataMailbox) {
			select {
			case news <- struct{}{}:
			default:
			}
		},
		Expunge: func(uint32) {
			select {
			case news <- struct{}{}:
			default:
			}
		},
	})
	if err != nil {
		return err
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	for first := true; ; first = false {
		if err := a.pass(ctx, c, id); err != nil {
			return err
		}
		if first {
			if err := a.orphans(ctx, id); err != nil {
				return err
			}
		}
		if _, err := c.Select("INBOX", &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
			return err
		}
		select { // our own SELECT is not news
		case <-news:
		default:
		}
		idle, err := c.Idle()
		if err != nil {
			return err
		}
		// Only the inbox is watched; the rest is looked at every few minutes.
		select {
		case <-ctx.Done():
		case <-c.Closed():
		case <-news:
		case <-kick:
		case <-time.After(3 * time.Minute):
		}
		if err := errors.Join(idle.Close(), idle.Wait()); err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

// Sync copies one account once.
func (a *App) Sync(ctx context.Context, id int64) error {
	_, c, err := a.open(ctx, id, nil)
	if err != nil {
		return err
	}
	defer c.Close()
	return a.pass(ctx, c, id)
}

type folder struct {
	id          int64
	name, role  string
	uidvalidity uint32
}

func role(l *imap.ListData) string {
	if strings.EqualFold(l.Mailbox, "INBOX") {
		return "inbox"
	}
	for attr, r := range map[imap.MailboxAttr]string{
		imap.MailboxAttrSent: "sent", imap.MailboxAttrDrafts: "drafts", imap.MailboxAttrTrash: "trash",
		imap.MailboxAttrJunk: "junk", imap.MailboxAttrArchive: "archive",
	} {
		if slices.Contains(l.Attrs, attr) {
			return r
		}
	}
	// Servers that don't mark them: the usual English names.
	switch strings.ToLower(l.Mailbox) {
	case "sent", "sent items", "sent messages":
		return "sent"
	case "drafts":
		return "drafts"
	case "trash", "deleted items", "deleted messages":
		return "trash"
	case "junk", "spam", "junk e-mail":
		return "junk"
	case "archive":
		return "archive"
	}
	return ""
}

func (a *App) pass(ctx context.Context, c *imapclient.Client, id int64) error {
	l := a.lock(id)
	l.Lock()
	defer l.Unlock()
	listed, err := c.List("", "*", nil).Collect()
	if err != nil {
		return fmt.Errorf("list folders: %w", err)
	}
	var folders []folder
	var names []string
	for _, item := range listed {
		if slices.Contains(item.Attrs, imap.MailboxAttrNoSelect) || slices.Contains(item.Attrs, imap.MailboxAttrNonExistent) {
			continue
		}
		f := folder{name: item.Mailbox, role: role(item)}
		if err := a.DB.QueryRow(ctx, `
			INSERT INTO mail_folders (account_id, name, role) VALUES ($1, $2, $3)
			ON CONFLICT (account_id, name) DO UPDATE SET role = excluded.role
			RETURNING id, uidvalidity`, id, f.name, f.role).Scan(&f.id, &f.uidvalidity); err != nil {
			return err
		}
		folders, names = append(folders, f), append(names, f.name)
	}
	// Folders removed or renamed at the provider.
	rows, err := a.DB.Query(ctx, `SELECT m.id FROM mail_messages m JOIN mail_folders f ON f.id = m.folder_id WHERE f.account_id = $1 AND NOT f.name = ANY($2)`, id, names)
	if err != nil {
		return err
	}
	gone, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	a.removeFiles(id, gone)
	if _, err := a.DB.Exec(ctx, `DELETE FROM mail_folders WHERE account_id = $1 AND NOT name = ANY($2)`, id, names); err != nil {
		return err
	}
	// The inbox first: it is what people wait for.
	slices.SortStableFunc(folders, func(a, b folder) int {
		switch {
		case a.role == "inbox":
			return -1
		case b.role == "inbox":
			return 1
		}
		return 0
	})
	for _, f := range folders {
		if err := a.copyFolder(ctx, c, id, f); err != nil {
			return fmt.Errorf("folder %q: %w", f.name, err)
		}
	}
	_, err = a.DB.Exec(ctx, `UPDATE mail_accounts SET synced_at = now() WHERE id = $1`, id)
	return err
}

func (a *App) path(accountID, messageID int64) string {
	return filepath.Join(a.Dir, strconv.FormatInt(accountID, 10), strconv.FormatInt(messageID, 10)+".eml")
}

func (a *App) removeFiles(accountID int64, messages []int64) {
	for _, m := range messages {
		os.Remove(a.path(accountID, m))
	}
}

type known struct {
	id                      int64
	seen, flagged, answered bool
}

func (a *App) copyFolder(ctx context.Context, c *imapclient.Client, accountID int64, f folder) error {
	sel, err := c.Select(f.name, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return err
	}
	rows, err := a.DB.Query(ctx, `SELECT uid, id, seen, flagged, answered FROM mail_messages WHERE folder_id = $1`, f.id)
	if err != nil {
		return err
	}
	local := map[imap.UID]known{}
	var (
		uid int64
		k   known
	)
	if _, err := pgx.ForEachRow(rows, []any{&uid, &k.id, &k.seen, &k.flagged, &k.answered}, func() error {
		local[imap.UID(uid)] = k
		return nil
	}); err != nil {
		return err
	}
	drop := func(ids []int64) error {
		if len(ids) == 0 {
			return nil
		}
		if _, err := a.DB.Exec(ctx, `DELETE FROM mail_messages WHERE id = ANY($1)`, ids); err != nil {
			return err
		}
		a.removeFiles(accountID, ids)
		return nil
	}
	// The server renumbered the folder: the old numbers mean nothing now.
	if f.uidvalidity != sel.UIDValidity {
		var all []int64
		for _, k := range local {
			all = append(all, k.id)
		}
		if err := drop(all); err != nil {
			return err
		}
		clear(local)
		if _, err := a.DB.Exec(ctx, `UPDATE mail_folders SET uidvalidity = $2 WHERE id = $1`, f.id, int64(sel.UIDValidity)); err != nil {
			return err
		}
	}

	var remote []imap.UID
	if sel.NumMessages > 0 {
		found, err := c.UIDSearch(&imap.SearchCriteria{NotFlag: []imap.Flag{imap.FlagDeleted}}, nil).Wait()
		if err != nil {
			return fmt.Errorf("search: %w", err)
		}
		remote = found.AllUIDs()
	}
	there := make(map[imap.UID]bool, len(remote))
	for _, u := range remote {
		there[u] = true
	}
	var gone []int64
	var old imap.UIDSet
	for u, k := range local {
		if !there[u] {
			gone = append(gone, k.id)
		} else {
			old.AddNum(u)
		}
	}
	if err := drop(gone); err != nil {
		return err
	}
	if len(old) > 0 {
		flags, err := c.Fetch(old, &imap.FetchOptions{UID: true, Flags: true}).Collect()
		if err != nil {
			return fmt.Errorf("read flags: %w", err)
		}
		for _, m := range flags {
			k, ok := local[m.UID]
			seen, flagged, answered := slices.Contains(m.Flags, imap.FlagSeen), slices.Contains(m.Flags, imap.FlagFlagged), slices.Contains(m.Flags, imap.FlagAnswered)
			if !ok || (seen == k.seen && flagged == k.flagged && answered == k.answered) {
				continue
			}
			if _, err := a.DB.Exec(ctx, `UPDATE mail_messages SET seen=$2, flagged=$3, answered=$4 WHERE id=$1`, k.id, seen, flagged, answered); err != nil {
				return err
			}
		}
	}

	var fresh []imap.UID
	for _, u := range remote {
		if _, ok := local[u]; !ok {
			fresh = append(fresh, u)
		}
	}
	slices.SortFunc(fresh, func(a, b imap.UID) int { return int(int64(b) - int64(a)) }) // newest first
	for batch := range slices.Chunk(fresh, 100) {
		metas, err := c.Fetch(imap.UIDSetNum(batch...), &imap.FetchOptions{UID: true, Flags: true, RFC822Size: true, InternalDate: true}).Collect()
		if err != nil {
			return fmt.Errorf("list new mail: %w", err)
		}
		slices.SortFunc(metas, func(a, b *imapclient.FetchMessageBuffer) int { return int(int64(b.UID) - int64(a.UID)) })
		for _, m := range metas {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := a.copyMessage(ctx, c, accountID, f.id, m); err != nil {
				return fmt.Errorf("message %d: %w", m.UID, err)
			}
		}
	}
	return nil
}

// fetch writes a message, or only its headers, to w.
func fetch(c *imapclient.Client, uid imap.UID, headersOnly bool, w io.Writer) error {
	section := &imap.FetchItemBodySection{Peek: true}
	if headersOnly {
		section.Specifier = imap.PartSpecifierHeader
	}
	cmd := c.Fetch(imap.UIDSetNum(uid), &imap.FetchOptions{BodySection: []*imap.FetchItemBodySection{section}})
	got := false
	for msg := cmd.Next(); msg != nil; msg = cmd.Next() {
		for item := msg.Next(); item != nil; item = msg.Next() {
			if body, ok := item.(imapclient.FetchItemDataBodySection); ok && body.Literal != nil {
				if _, err := io.Copy(w, body.Literal); err != nil {
					cmd.Close()
					return err
				}
				got = true
			}
		}
	}
	if err := cmd.Close(); err != nil {
		return err
	}
	if !got {
		return errNotFound
	}
	return nil
}

func join(list []mailx.Address) string {
	parts := make([]string, len(list))
	for i, v := range list {
		parts[i] = strings.TrimSpace(v.Name + " " + v.Email)
	}
	return strings.Join(parts, ", ")
}

func cut(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}

func (a *App) copyMessage(ctx context.Context, c *imapclient.Client, accountID, folderID int64, meta *imapclient.FetchMessageBuffer) error {
	dir := filepath.Join(a.Dir, strconv.FormatInt(accountID, 10))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "new-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	big := meta.RFC822Size > maxStored
	if err := fetch(c, meta.UID, big, tmp); err != nil {
		if errors.Is(err, errNotFound) {
			return nil // deleted while we were looking
		}
		return err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	m, err := mailx.Parse(tmp)
	if err != nil {
		m = &mailx.Message{Subject: "(this message could not be read)"}
	}
	date := m.Date
	if date.IsZero() || date.After(meta.InternalDate.Add(48*time.Hour)) {
		date = meta.InternalDate
	}
	var id int64
	err = a.DB.QueryRow(ctx, `
		INSERT INTO mail_messages (folder_id, uid, message_id, refs, subject, from_name, from_addr, to_addrs, cc_addrs,
			sent_at, seen, flagged, answered, has_files, size, snippet, body)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)
		ON CONFLICT (folder_id, uid) DO NOTHING RETURNING id`,
		folderID, int64(meta.UID), m.MessageID, strings.Join(m.References, " "), cut(m.Subject, 500), cut(m.From.Name, 200), cut(m.From.Email, 254),
		cut(join(m.To), 4000), cut(join(m.Cc), 4000), date,
		slices.Contains(meta.Flags, imap.FlagSeen), slices.Contains(meta.Flags, imap.FlagFlagged), slices.Contains(meta.Flags, imap.FlagAnswered),
		len(m.Files) > 0, meta.RFC822Size, cut(strings.Join(strings.Fields(cut(m.Text, 1000)), " "), 200), cut(m.Text, maxBody),
	).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil || big {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), a.path(accountID, id))
}
