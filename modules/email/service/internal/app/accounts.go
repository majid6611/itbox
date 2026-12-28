package app

import (
	"context"
	"errors"
	"net/http"
	"net/mail"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"it-platform/email/internal/mailx"
	"it-platform/email/internal/provider"
)

type settings struct {
	Provider string          `json:"provider"`
	IMAP     provider.Server `json:"imap"`
	SMTP     provider.Server `json:"smtp"`
	APIURL   string          `json:"api_url"`
	APIUser  string          `json:"api_user"`
	apiKey   string          // sealed
}

const apiOwner = "provider-api"

func (a *App) settings(ctx context.Context) (settings, error) {
	var s settings
	err := a.DB.QueryRow(ctx, `SELECT provider, imap_host, imap_port, imap_security, smtp_host, smtp_port, smtp_security, api_url, api_user, api_key FROM mail_settings`).
		Scan(&s.Provider, &s.IMAP.Host, &s.IMAP.Port, &s.IMAP.Security, &s.SMTP.Host, &s.SMTP.Port, &s.SMTP.Security, &s.APIURL, &s.APIUser, &s.apiKey)
	return s, err
}

type account struct {
	ID       int64      `json:"id"`
	Username string     `json:"username,omitempty"`
	Address  string     `json:"address"`
	Name     string     `json:"name"`
	Problem  string     `json:"problem"`
	SyncedAt *time.Time `json:"synced_at"`
	password string     // sealed
}

const accountColumns = `id, username, address, name, problem, synced_at, password`

func scanAccount(row pgx.CollectableRow) (account, error) {
	var v account
	err := row.Scan(&v.ID, &v.Username, &v.Address, &v.Name, &v.Problem, &v.SyncedAt, &v.password)
	return v, err
}

func (a *App) accounts(ctx context.Context, where string, args ...any) ([]account, error) {
	rows, err := a.DB.Query(ctx, `SELECT `+accountColumns+` FROM mail_accounts `+where+` ORDER BY address, id`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanAccount)
}

// owned is the person's own account, or "not there": someone else's looks the
// same as none.
func (a *App) owned(ctx context.Context, user string, id int64) (account, error) {
	rows, err := a.accounts(ctx, `WHERE id = $1 AND username = $2`, id, user)
	if err != nil {
		return account{}, err
	}
	if len(rows) == 0 {
		return account{}, errNotFound
	}
	return rows[0], nil
}

// login is what's needed to reach the account's mail.
func (a *App) login(ctx context.Context, acc account) (mailx.Login, error) {
	s, err := a.settings(ctx)
	if err != nil {
		return mailx.Login{}, err
	}
	password, err := a.Box.Open(acc.password, acc.Username)
	if err != nil {
		// A restored server has a new key: the person types it again.
		if _, err := a.DB.Exec(ctx, `UPDATE mail_accounts SET problem = 'password' WHERE id = $1`, acc.ID); err != nil {
			return mailx.Login{}, err
		}
		return mailx.Login{}, refuse(http.StatusConflict, "Enter the mail password again.")
	}
	return mailx.Login{Address: acc.Address, Password: password, IMAP: s.IMAP, SMTP: s.SMTP}, nil
}

func (a *App) setup(r *http.Request, user string) (any, error) {
	s, err := a.settings(r.Context())
	if err != nil {
		return nil, err
	}
	accounts, err := a.accounts(r.Context(), `WHERE username = $1`, user)
	if err != nil {
		return nil, err
	}
	p, ok := provider.ByID(s.Provider)
	out := map[string]any{"configured": ok && s.IMAP.Host != "" && s.SMTP.Host != "", "accounts": accounts}
	if ok {
		out["provider"] = map[string]string{"id": p.ID, "name": p.Name}
	}
	return out, nil
}

func address(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	parsed, err := mail.ParseAddress(s)
	if err != nil || parsed.Address != s || len(s) > 254 {
		return "", bad("That is not an email address.")
	}
	return s, nil
}

// check signs in once, so a wrong password is told now.
func (a *App) check(ctx context.Context, addr, password string) error {
	s, err := a.settings(ctx)
	if err != nil {
		return err
	}
	if s.IMAP.Host == "" || s.SMTP.Host == "" {
		return refuse(http.StatusConflict, "Email is not set up yet. Ask your administrator.")
	}
	c, err := a.Mail.IMAP(ctx, mailx.Login{Address: addr, Password: password, IMAP: s.IMAP}, nil)
	if errors.Is(err, mailx.ErrPassword) {
		return err
	}
	if err != nil {
		return refuse(http.StatusBadGateway, "The mail server could not be reached. Try again, or ask your administrator.")
	}
	c.Logout().Wait()
	return c.Close()
}

// addAccount saves a checked account and starts copying its mail.
func (a *App) addAccount(ctx context.Context, user, addr, name, password string) (int64, error) {
	var id int64
	err := a.DB.QueryRow(ctx, `
		INSERT INTO mail_accounts (username, address, name, password) VALUES ($1, $2, $3, $4)
		ON CONFLICT (username, address) DO UPDATE SET name = excluded.name, password = excluded.password, problem = ''
		RETURNING id`, user, addr, strings.TrimSpace(name), a.Box.Seal(password, user)).Scan(&id)
	if err == nil {
		a.kick(id)
	}
	return id, err
}

type accountBody struct {
	Address  string `json:"address"`
	Name     string `json:"name"`
	Password string `json:"password"`
}

func (a *App) connect(r *http.Request, user string) (any, error) {
	var in accountBody
	if err := read(r, &in); err != nil {
		return nil, err
	}
	addr, err := address(in.Address)
	if err != nil {
		return nil, err
	}
	if in.Password == "" || len(in.Name) > 200 {
		return nil, bad("Enter the mail password.")
	}
	if err := a.check(r.Context(), addr, in.Password); err != nil {
		return nil, err
	}
	id, err := a.addAccount(r.Context(), user, addr, in.Name, in.Password)
	if err != nil {
		return nil, err
	}
	return map[string]int64{"id": id}, nil
}

func (a *App) updateAccount(r *http.Request, user string) (any, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	acc, err := a.owned(r.Context(), user, id)
	if err != nil {
		return nil, err
	}
	var in accountBody
	if err := read(r, &in); err != nil {
		return nil, err
	}
	if len(in.Name) > 200 {
		return nil, bad("That name is too long.")
	}
	if in.Password != "" {
		if err := a.check(r.Context(), acc.Address, in.Password); err != nil {
			return nil, err
		}
		_, err = a.addAccount(r.Context(), user, acc.Address, in.Name, in.Password)
		return nil, err
	}
	_, err = a.DB.Exec(r.Context(), `UPDATE mail_accounts SET name = $2 WHERE id = $1`, id, strings.TrimSpace(in.Name))
	return nil, err
}

// forget removes an account and every local copy of its mail. Nothing at the
// provider is touched.
func (a *App) forget(ctx context.Context, id int64) error {
	if _, err := a.DB.Exec(ctx, `DELETE FROM mail_accounts WHERE id = $1`, id); err != nil {
		return err
	}
	a.stop(id)
	// A pass under way finishes its step first, so it can't write files back.
	l := a.lock(id)
	l.Lock()
	defer l.Unlock()
	return os.RemoveAll(filepath.Join(a.Dir, strconv.FormatInt(id, 10)))
}

func (a *App) removeAccount(r *http.Request, user string) (any, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	if _, err := a.owned(r.Context(), user, id); err != nil {
		return nil, err
	}
	return nil, a.forget(r.Context(), id)
}

func (a *App) adminRemoveAccount(r *http.Request) (any, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	return nil, a.forget(r.Context(), id)
}

func (a *App) syncNow(r *http.Request, user string) (any, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	if _, err := a.owned(r.Context(), user, id); err != nil {
		return nil, err
	}
	a.kick(id)
	return nil, nil
}

// ---- the admin's side ----

func (a *App) getSettings(r *http.Request) (any, error) {
	s, err := a.settings(r.Context())
	if err != nil {
		return nil, err
	}
	accounts, err := a.accounts(r.Context(), ``)
	if err != nil {
		return nil, err
	}
	people, err := a.People(r.Context())
	if err != nil {
		// Without the directory the page still works; nobody can be picked.
		people = nil
	}
	return map[string]any{
		"settings": s, "has_key": s.apiKey != "", "providers": provider.All(),
		"accounts": accounts, "people": people,
	}, nil
}

func validServer(s provider.Server) bool {
	return s.Host != "" && len(s.Host) <= 253 && !strings.ContainsAny(s.Host, "/:@ \r\n") &&
		s.Port > 0 && s.Port < 65536 && (s.Security == "tls" || s.Security == "starttls")
}

func (a *App) putSettings(r *http.Request) (any, error) {
	var in struct {
		settings
		APIKey string `json:"api_key"`
	}
	if err := read(r, &in); err != nil {
		return nil, err
	}
	p, ok := provider.ByID(in.Provider)
	if !ok {
		return nil, bad("Choose a provider.")
	}
	if !validServer(in.IMAP) || !validServer(in.SMTP) {
		return nil, bad("Check the server names and ports.")
	}
	if p.APIURL == "" {
		in.APIURL, in.APIUser, in.APIKey = "", "", ""
	} else if in.APIURL == "" {
		in.APIURL = p.APIURL
	}
	if in.APIURL != "" && !strings.HasPrefix(in.APIURL, "https://") {
		return nil, bad("The API address must start with https://")
	}
	ctx := r.Context()
	old, err := a.settings(ctx)
	if err != nil {
		return nil, err
	}
	// A saved key is only ever sent to the address it was saved for.
	key := old.apiKey
	if old.Provider != in.Provider || old.APIURL != in.APIURL {
		key = ""
	}
	if in.APIKey != "" {
		key = a.Box.Seal(strings.TrimSpace(in.APIKey), apiOwner)
	}
	if p.APIURL == "" {
		key = ""
	}
	// Likewise the passwords: with other servers, each person types theirs
	// again instead of it being sent somewhere new without them knowing.
	moved := old.Provider != "" && (old.IMAP.Host != in.IMAP.Host || old.SMTP.Host != in.SMTP.Host)
	err = pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE mail_settings SET provider=$1, imap_host=$2, imap_port=$3, imap_security=$4,
			smtp_host=$5, smtp_port=$6, smtp_security=$7, api_url=$8, api_user=$9, api_key=$10`,
			in.Provider, in.IMAP.Host, in.IMAP.Port, in.IMAP.Security, in.SMTP.Host, in.SMTP.Port, in.SMTP.Security,
			in.APIURL, strings.TrimSpace(in.APIUser), key); err != nil {
			return err
		}
		if moved {
			if _, err := tx.Exec(ctx, `UPDATE mail_accounts SET password = '', problem = 'password'`); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil && moved {
		a.stopAll()
	}
	return nil, err
}
