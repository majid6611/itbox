package mailx

import (
	"strings"
	"testing"
)

const sample = "From: =?utf-8?q?Zo=C3=AB?= <zoe@example.com>\r\n" +
	"To: Sam <sam@example.com>, lee@example.com\r\n" +
	"Subject: =?iso-8859-1?q?Caf=E9?= plans\r\n" +
	"Date: Mon, 2 Nov 2026 10:00:00 +0000\r\n" +
	"Message-ID: <one@example.com>\r\n" +
	"MIME-Version: 1.0\r\n" +
	"Content-Type: multipart/mixed; boundary=m\r\n\r\n" +
	"--m\r\nContent-Type: multipart/alternative; boundary=a\r\n\r\n" +
	"--a\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nSee you at 10.\r\n" +
	"--a\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>See you at <b>10</b>.</p><img src=\"cid:logo\">\r\n" +
	"--a--\r\n" +
	"--m\r\nContent-Type: image/png\r\nContent-ID: <logo>\r\nContent-Disposition: inline\r\nContent-Transfer-Encoding: base64\r\n\r\niVBORw0=\r\n" +
	"--m\r\nContent-Type: application/pdf\r\nContent-Disposition: attachment; filename=\"../../menu.pdf\"\r\n\r\nPDFDATA\r\n" +
	"--m--\r\n"

func TestParseReadsHeadersBodiesAndFiles(t *testing.T) {
	m, err := Parse(strings.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	if m.Subject != "Café plans" || m.From.Name != "Zoë" || m.From.Email != "zoe@example.com" || len(m.To) != 2 || m.MessageID != "one@example.com" {
		t.Fatalf("headers: %+v", m)
	}
	if m.Text != "See you at 10." || !strings.Contains(m.HTML, "<b>10</b>") {
		t.Fatalf("bodies: %q %q", m.Text, m.HTML)
	}
	// The picture inside the text is shown in place, not listed as a file.
	if !strings.Contains(m.HTML, "data:image/png;base64,") {
		t.Fatalf("inline picture: %q", m.HTML)
	}
	if len(m.Files) != 1 || m.Files[0].Name != "menu.pdf" || string(m.Files[0].Data) != "PDFDATA" {
		t.Fatalf("files: %+v", m.Files)
	}
}

func TestParseSurvivesBrokenMail(t *testing.T) {
	for name, raw := range map[string]string{
		"unknown charset": "Subject: hi\r\nContent-Type: text/plain; charset=x-nonsense\r\n\r\nstill readable",
		"nul and bad utf": "Subject: hi\x00\xff\r\n\r\nstill readable\x00\xfe",
		"bad date":        "Date: yesterday-ish\r\nSubject: hi\r\n\r\nstill readable",
		"bad address":     "From: <<<\r\nSubject: hi\r\n\r\nstill readable",
		"cut multipart":   "Content-Type: multipart/mixed; boundary=z\r\n\r\n--z\r\nContent-Type: text/plain\r\n\r\nstill readable",
		"html only":       "Content-Type: text/html\r\n\r\n<style>p{}</style><p>still&nbsp;readable</p>",
	} {
		m, err := Parse(strings.NewReader(raw))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		all := m.Subject + m.Text + m.From.Email
		if !strings.Contains(strings.ReplaceAll(m.Text, "\u00a0", " "), "still readable") {
			t.Errorf("%s: text %q", name, m.Text)
		}
		if strings.ContainsRune(all, 0) || strings.ToValidUTF8(all, "?") != all {
			t.Errorf("%s: unsafe to store: %q", name, all)
		}
	}
}

func TestComposeRoundTripAndNoHeaderInjection(t *testing.T) {
	raw, err := Compose(Outgoing{
		From: Address{Name: "Sam", Email: "sam@example.com"}, To: []Address{{Email: "zoe@example.com"}},
		Bcc:     []Address{{Email: "hidden@example.com"}},
		Subject: "Re: Café\r\nBcc: evil@example.com", Text: "Fine.\nSee you.",
		InReplyTo: "one@example.com", References: []string{"zero@example.com", "one@example.com"},
		Files: []File{{Name: "a.txt", Type: "text/plain", Data: []byte("x")}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "hidden@example.com") || strings.Contains(string(raw), "\nBcc:") {
		t.Fatalf("Bcc leaked into the headers:\n%s", raw)
	}
	m, _ := Parse(strings.NewReader(string(raw)))
	if m.Text != "Fine.\nSee you." || len(m.Files) != 1 || m.InReplyTo != "one@example.com" || len(m.References) != 2 || m.MessageID == "" {
		t.Fatalf("%+v", m)
	}
}
