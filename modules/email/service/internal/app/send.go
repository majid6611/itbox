package app

import (
	"context"
	"net/http"
	"net/mail"
	"slices"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"it-platform/email/internal/dbx"
	"it-platform/email/internal/mailx"
	"it-platform/email/internal/provider"
)

const (
	maxFiles      = 15 << 20 // most providers refuse more after encoding
	maxRequest    = 22 << 20 // the files as base64, plus the text
	maxRecipients = 100
)

type outgoing struct {
	Account int64  `json:"account"`
	To      string `json:"to"`
	Cc      string `json:"cc"`
	Bcc     string `json:"bcc"`
	Subject string `json:"subject"`
	Text    string `json:"text"`
	// ReplyTo is the message being answered; ForwardOf one being passed on.
	ReplyTo   int64 `json:"reply_to"`
	ForwardOf int64 `json:"forward_of"`
	// DraftID is the saved draft this replaces.
	DraftID int64 `json:"draft_id"`
	// Keep are the file numbers to take from the draft, or else from the
	// forwarded message.
	Keep  []int        `json:"keep"`
	Files []mailx.File `json:"files"`
	Draft bool         `json:"draft"`
}

func recipients(s string) ([]mailx.Address, error) {
	s = strings.Trim(strings.ReplaceAll(s, ";", ","), ", \t")
	if s == "" {
		return nil, nil
	}
	list, err := mail.ParseAddressList(s)
	if err != nil {
		return nil, bad("Check the email addresses.")
	}
	out := make([]mailx.Address, len(list))
	for i, a := range list {
		out[i] = mailx.Address{Name: a.Name, Email: a.Address}
	}
	return out, nil
}

// compose builds the message and returns the message being answered and the
// draft being replaced, if any.
func (a *App) compose(ctx context.Context, user string, acc account, in outgoing) (o mailx.Outgoing, answered, draft *stored, err error) {
	o = mailx.Outgoing{From: mailx.Address{Name: acc.Name, Email: acc.Address}, Subject: in.Subject, Text: in.Text, Files: in.Files, KeepBcc: in.Draft}
	for _, f := range []struct {
		text string
		into *[]mailx.Address
	}{{in.To, &o.To}, {in.Cc, &o.Cc}, {in.Bcc, &o.Bcc}} {
		if *f.into, err = recipients(f.text); err != nil {
			return
		}
	}
	if len(o.To)+len(o.Cc)+len(o.Bcc) > maxRecipients {
		err = bad("That is too many people for one message.")
		return
	}
	var source *stored
	if in.DraftID > 0 {
		m, e := a.owns(ctx, user, in.DraftID)
		if e != nil {
			err = e
			return
		}
		if m.role != "drafts" || m.AccountID != acc.ID {
			err = errNotFound
			return
		}
		draft, source = &m, &m
		full, e := a.original(ctx, m)
		if e != nil {
			err = e
			return
		}
		o.InReplyTo, o.References = full.InReplyTo, full.References
	}
	if in.ReplyTo > 0 {
		m, e := a.owns(ctx, user, in.ReplyTo)
		if e != nil {
			err = e
			return
		}
		answered = &m
		if m.messageID != "" {
			o.InReplyTo = m.messageID
			o.References = append(strings.Fields(m.refs), m.messageID)
		}
	}
	if in.ForwardOf > 0 && source == nil {
		m, e := a.owns(ctx, user, in.ForwardOf)
		if e != nil {
			err = e
			return
		}
		source = &m
	}
	if len(in.Keep) > 0 {
		if source == nil {
			err = errNotFound
			return
		}
		full, e := a.original(ctx, *source)
		if e != nil {
			err = e
			return
		}
		for i, f := range full.Files {
			if slices.Contains(in.Keep, i) {
				o.Files = append(o.Files, f)
			}
		}
	}
	size := 0
	for _, f := range o.Files {
		size += len(f.Data)
	}
	if size > maxFiles {
		err = refuse(http.StatusRequestEntityTooLarge, "Attachments can be up to 15 MB together.")
	}
	return
}

// appendTo files a copy of a message in the folder with that role, making the
// folder if the account has none.
func (a *App) appendTo(ctx context.Context, accountID int64, role, fallback string, flag imap.Flag, raw []byte) error {
	name, err := a.folderFor(ctx, accountID, role)
	if err != nil {
		return err
	}
	_, c, err := a.open(ctx, accountID, nil)
	if err != nil {
		return err
	}
	defer c.Close()
	if name == "" {
		name = fallback
		if err := c.Create(name, nil).Wait(); err != nil {
			return err
		}
	}
	if err := appendMessage(c, name, flag, raw); err != nil {
		return err
	}
	return c.Logout().Wait()
}

func appendMessage(c *imapclient.Client, folder string, flag imap.Flag, raw []byte) error {
	cmd := c.Append(folder, int64(len(raw)), &imap.AppendOptions{Flags: []imap.Flag{flag}})
	if _, err := cmd.Write(raw); err != nil {
		return err
	}
	if err := cmd.Close(); err != nil {
		return err
	}
	_, err := cmd.Wait()
	return err
}

func (a *App) dropDraft(ctx context.Context, draft stored) error {
	if err := a.onServer(ctx, draft, true, func(c *imapclient.Client) error { return remove(c, draft.uid) }); err != nil {
		return err
	}
	return a.gone(ctx, draft)
}

func (a *App) send(r *http.Request, user string) (any, error) {
	var in outgoing
	if err := read(r, &in); err != nil {
		return nil, err
	}
	ctx := r.Context()
	acc, err := a.owned(ctx, user, in.Account)
	if err != nil {
		return nil, err
	}
	o, answered, draft, err := a.compose(ctx, user, acc, in)
	if err != nil {
		return nil, err
	}
	var to []string
	for _, v := range slices.Concat(o.To, o.Cc, o.Bcc) {
		to = append(to, v.Email)
	}
	if !in.Draft && len(to) == 0 {
		return nil, bad("Who is it for? Add at least one address.")
	}
	raw, err := mailx.Compose(o)
	if err != nil {
		return nil, err
	}
	if in.Draft {
		if err := a.appendTo(ctx, acc.ID, "drafts", "Drafts", imap.FlagDraft, raw); err != nil {
			return nil, err
		}
		a.kick(acc.ID)
		// The new one is saved before the old one goes.
		if draft != nil {
			return nil, a.dropDraft(ctx, *draft)
		}
		return nil, nil
	}

	l, err := a.login(ctx, acc)
	if err != nil {
		return nil, err
	}
	if err := a.Mail.Send(ctx, l, to, raw); err != nil {
		if reason, ok := mailx.Refusal(err); ok {
			return nil, refuse(http.StatusBadGateway, "Your provider did not accept the message: "+reason)
		}
		return nil, err
	}
	// Sent: from here nothing may report failure, or it would be sent twice.
	s, err := a.settings(ctx)
	p, _ := provider.ByID(s.Provider)
	warning := ""
	if err == nil && !p.SavesSent {
		if err := a.appendTo(context.WithoutCancel(ctx), acc.ID, "sent", "Sent", imap.FlagSeen, raw); err != nil {
			dbx.SystemLog("warn", "account %d: sent, but no copy saved: %v", acc.ID, err)
			warning = "no_copy"
		}
	}
	if answered != nil {
		if err := a.onServer(ctx, *answered, true, func(c *imapclient.Client) error { return store(c, answered.uid, true, imap.FlagAnswered) }); err == nil {
			a.DB.Exec(ctx, `UPDATE mail_messages SET answered = true WHERE id = $1`, answered.ID)
		}
	}
	if draft != nil {
		if err := a.dropDraft(ctx, *draft); err != nil {
			dbx.SystemLog("warn", "account %d: sent, but the draft stayed: %v", acc.ID, err)
		}
	}
	a.kick(acc.ID)
	return map[string]string{"warning": warning}, nil
}
