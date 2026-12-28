// Package mailx is standard email: reading a message, writing one, and
// talking IMAP and SMTP. Nothing here knows which provider it is.
package mailx

import (
	"encoding/base64"
	"errors"
	"html"
	"io"
	"mime"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset" // every common charset
	"github.com/emersion/go-message/mail"
)

type Address struct {
	Name  string `json:"name,omitempty"`
	Email string `json:"email"`
}

type File struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Data []byte `json:"data"`
}

type Message struct {
	Subject     string
	From        Address
	To, Cc, Bcc []Address
	Date        time.Time
	MessageID   string
	InReplyTo   string
	References  []string
	Text, HTML  string
	Files       []File
}

const (
	maxText  = 1 << 20 // one body part kept for reading
	maxParts = 200
)

// clean makes a string safe to store: Postgres refuses NUL and broken UTF-8.
func clean(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "")
}

// Parse reads a message. Real mail is often broken, so a bad header or part is
// skipped rather than failing the whole message.
func Parse(r io.Reader) (*Message, error) {
	entity, err := message.Read(r)
	if entity == nil || (err != nil && !message.IsUnknownCharset(err) && !message.IsUnknownEncoding(err)) {
		return nil, errors.Join(errors.New("not a mail message"), err)
	}
	h := mail.Header{Header: entity.Header}
	m := &Message{}
	if s, err := h.Subject(); err == nil {
		m.Subject = clean(s)
	} else {
		m.Subject = clean(h.Get("Subject"))
	}
	if from := addresses(h, "From"); len(from) > 0 {
		m.From = from[0]
	}
	m.To, m.Cc, m.Bcc = addresses(h, "To"), addresses(h, "Cc"), addresses(h, "Bcc")
	m.Date, _ = h.Date()
	id, _ := h.MessageID()
	m.MessageID = clean(id)
	if ids, err := h.MsgIDList("In-Reply-To"); err == nil && len(ids) > 0 {
		m.InReplyTo = clean(ids[0])
	}
	if ids, err := h.MsgIDList("References"); err == nil {
		for _, ref := range ids {
			m.References = append(m.References, clean(ref))
		}
	}
	p := &parser{m: m, inline: map[string]string{}}
	p.walk(entity, 0)
	m.Text = strings.TrimRight(strings.ReplaceAll(m.Text, "\r\n", "\n"), "\n")
	if m.Text == "" && m.HTML != "" {
		m.Text = textOf(m.HTML)
	}
	for cid, data := range p.inline {
		m.HTML = strings.ReplaceAll(m.HTML, "cid:"+cid, data)
	}
	return m, nil
}

func addresses(h mail.Header, key string) []Address {
	list, err := h.AddressList(key)
	if err != nil {
		if raw := strings.TrimSpace(h.Get(key)); raw != "" {
			return []Address{{Email: clean(raw)}}
		}
		return nil
	}
	var out []Address
	for _, a := range list {
		out = append(out, Address{Name: clean(a.Name), Email: clean(a.Address)})
	}
	return out
}

type parser struct {
	m      *Message
	parts  int
	inline map[string]string // Content-ID -> data: address
}

func (p *parser) walk(e *message.Entity, depth int) {
	if p.parts++; p.parts > maxParts || depth > 20 {
		return
	}
	if mr := e.MultipartReader(); mr != nil {
		for {
			part, err := mr.NextPart()
			if part == nil || (err != nil && !message.IsUnknownCharset(err) && !message.IsUnknownEncoding(err)) {
				return
			}
			p.walk(part, depth+1)
		}
	}
	kind, params, _ := e.Header.ContentType()
	if kind == "" {
		kind = "text/plain"
	}
	disposition, dparams, _ := e.Header.ContentDisposition()
	name := dparams["filename"]
	if name == "" {
		name = params["name"]
	}
	if decoded, err := new(mime.WordDecoder).DecodeHeader(name); err == nil {
		name = decoded
	}
	body := disposition != "attachment" && name == ""
	switch {
	case body && kind == "text/plain":
		data, _ := io.ReadAll(io.LimitReader(e.Body, maxText))
		p.m.Text += clean(string(data))
	case body && kind == "text/html":
		data, _ := io.ReadAll(io.LimitReader(e.Body, maxText))
		p.m.HTML += clean(string(data))
	default:
		data, _ := io.ReadAll(e.Body)
		cid := strings.Trim(e.Header.Get("Content-Id"), "<> ")
		if cid != "" && disposition != "attachment" && strings.HasPrefix(kind, "image/") && kind != "image/svg+xml" && len(data) < 2<<20 {
			p.inline[cid] = "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(data)
			return
		}
		p.m.Files = append(p.m.Files, File{Name: fileName(name, kind), Type: clean(kind), Data: data})
	}
}

// fileName keeps only the last part of a name the sender chose.
func fileName(name, kind string) string {
	name = path.Base(strings.ReplaceAll(clean(name), "\\", "/"))
	if name == "." || name == "/" || name == ".." {
		name = "attachment"
		if kind == "message/rfc822" {
			name = "message.eml"
		}
	}
	return name
}

var (
	hidden = regexp.MustCompile(`(?is)<(style|script|head)[^>]*>.*?</(style|script|head)>`)
	breaks = regexp.MustCompile(`(?i)<(br|/p|/div|/tr|/li|/h[1-6])[^>]*>`)
	tags   = regexp.MustCompile(`(?s)<[^>]*>`)
	blanks = regexp.MustCompile(`\n\s*\n\s*`)
)

// textOf is for search, previews and the AI when a message has only HTML. It
// is never shown as HTML, so it doesn't have to be a sanitiser.
func textOf(s string) string {
	s = tags.ReplaceAllString(breaks.ReplaceAllString(hidden.ReplaceAllString(s, ""), "\n"), "")
	return strings.TrimSpace(blanks.ReplaceAllString(clean(html.UnescapeString(s)), "\n\n"))
}
