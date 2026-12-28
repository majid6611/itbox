package mailx

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"

	"it-platform/email/internal/provider"
)

// ErrPassword: the server refused the address and password. Trying again with
// the same ones only gets the account blocked.
var ErrPassword = errors.New("the mail server refused this address and password")

type Login struct {
	Address, Password string
	IMAP, SMTP        provider.Server
}

// Dialer connects to mail servers, always encrypted and with the certificate
// checked. Roots is only set by tests.
type Dialer struct {
	TLS *tls.Config
}

func (d Dialer) config(host string) *tls.Config {
	c := &tls.Config{}
	if d.TLS != nil {
		c = d.TLS.Clone()
	}
	c.ServerName, c.MinVersion = host, tls.VersionTLS12
	return c
}

func (d Dialer) conn(ctx context.Context, s provider.Server) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	addr := net.JoinHostPort(s.Host, strconv.Itoa(s.Port))
	var (
		c   net.Conn
		err error
	)
	if s.Security == "starttls" {
		c, err = (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	} else {
		c, err = (&tls.Dialer{Config: d.config(s.Host)}).DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return nil, fmt.Errorf("connect to %s: %w", addr, err)
	}
	return c, nil
}

// IMAP opens a signed-in connection. handler may be nil.
func (d Dialer) IMAP(ctx context.Context, l Login, handler *imapclient.UnilateralDataHandler) (*imapclient.Client, error) {
	conn, err := d.conn(ctx, l.IMAP)
	if err != nil {
		return nil, err
	}
	opts := &imapclient.Options{UnilateralDataHandler: handler, TLSConfig: d.config(l.IMAP.Host)}
	var c *imapclient.Client
	if l.IMAP.Security == "starttls" {
		if c, err = imapclient.NewStartTLS(conn, opts); err != nil {
			conn.Close()
			return nil, err
		}
	} else {
		c = imapclient.New(conn, opts)
	}
	if err := c.Login(l.Address, l.Password).Wait(); err != nil {
		c.Close()
		var refused *imap.Error
		if errors.As(err, &refused) && refused.Type == imap.StatusResponseTypeNo {
			return nil, ErrPassword
		}
		return nil, err
	}
	return c, nil
}

func (d Dialer) smtp(ctx context.Context, l Login) (*smtp.Client, error) {
	conn, err := d.conn(ctx, l.SMTP)
	if err != nil {
		return nil, err
	}
	var c *smtp.Client
	if l.SMTP.Security == "starttls" {
		if c, err = smtp.NewClientStartTLS(conn, d.config(l.SMTP.Host)); err != nil {
			conn.Close()
			return nil, err
		}
	} else {
		c = smtp.NewClient(conn)
	}
	if err := c.Auth(sasl.NewPlainClient("", l.Address, l.Password)); err != nil {
		c.Close()
		var refused *smtp.SMTPError
		if errors.As(err, &refused) && refused.Code == 535 {
			return nil, ErrPassword
		}
		return nil, err
	}
	return c, nil
}

// Send hands a composed message to the provider.
func (d Dialer) Send(ctx context.Context, l Login, to []string, message []byte) error {
	c, err := d.smtp(ctx, l)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.SendMail(l.Address, to, bytes.NewReader(message)); err != nil {
		return err
	}
	// The message is accepted; a failed goodbye changes nothing.
	_ = c.Quit()
	return nil
}

// Refusal is the server's own reason for not taking a message, if it gave one.
func Refusal(err error) (string, bool) {
	var refused *smtp.SMTPError
	if errors.As(err, &refused) {
		return clean(refused.Message), true
	}
	return "", false
}
