package mailx

import (
	"bytes"
	"io"
	"strings"
	"time"

	"github.com/emersion/go-message/mail"
)

type Outgoing struct {
	From        Address
	To, Cc, Bcc []Address
	Subject     string
	Text        string
	InReplyTo   string
	References  []string
	Files       []File
	// KeepBcc writes the Bcc header, for a draft that will be edited again.
	KeepBcc bool
}

func oneLine(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
}

func list(in []Address) []*mail.Address {
	out := make([]*mail.Address, len(in))
	for i, a := range in {
		out[i] = &mail.Address{Name: oneLine(a.Name), Address: oneLine(a.Email)}
	}
	return out
}

// Compose writes a message ready to send or to file.
func Compose(o Outgoing) ([]byte, error) {
	var h mail.Header
	h.SetDate(time.Now())
	h.SetSubject(oneLine(o.Subject))
	h.SetAddressList("From", list([]Address{o.From}))
	if len(o.To) > 0 {
		h.SetAddressList("To", list(o.To))
	}
	if len(o.Cc) > 0 {
		h.SetAddressList("Cc", list(o.Cc))
	}
	if len(o.Bcc) > 0 && o.KeepBcc {
		h.SetAddressList("Bcc", list(o.Bcc))
	}
	// The domain of the Message-ID is the sender's, not this server's name.
	_, domain, _ := strings.Cut(o.From.Email, "@")
	if err := h.GenerateMessageIDWithHostname(oneLine(domain)); err != nil {
		return nil, err
	}
	if o.InReplyTo != "" {
		h.SetMsgIDList("In-Reply-To", []string{oneLine(o.InReplyTo)})
	}
	if len(o.References) > 0 {
		refs := make([]string, len(o.References))
		for i, r := range o.References {
			refs[i] = oneLine(r)
		}
		h.SetMsgIDList("References", refs)
	}

	var out bytes.Buffer
	w, err := mail.CreateWriter(&out, h)
	if err != nil {
		return nil, err
	}
	var th mail.InlineHeader
	th.SetContentType("text/plain", map[string]string{"charset": "utf-8"})
	body, err := w.CreateSingleInline(th)
	if err != nil {
		return nil, err
	}
	if err := writeAll(body, []byte(o.Text)); err != nil {
		return nil, err
	}
	for _, f := range o.Files {
		var ah mail.AttachmentHeader
		kind := f.Type
		if kind == "" || strings.ContainsAny(kind, "\r\n;") {
			kind = "application/octet-stream"
		}
		ah.SetContentType(kind, nil)
		ah.SetFilename(oneLine(f.Name))
		ah.Set("Content-Transfer-Encoding", "base64")
		a, err := w.CreateAttachment(ah)
		if err != nil {
			return nil, err
		}
		if err := writeAll(a, f.Data); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func writeAll(w io.WriteCloser, data []byte) error {
	if _, err := w.Write(data); err != nil {
		return err
	}
	return w.Close()
}
