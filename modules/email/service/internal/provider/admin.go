package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
)

type Domain struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

type Mailbox struct {
	Address string `json:"address"`
	Name    string `json:"name"`
	Active  bool   `json:"active"`
	UsedMB  int64  `json:"used_mb"`
	QuotaMB int64  `json:"quota_mb"` // 0: the provider shows no limit per mailbox
}

type Alias struct {
	Address string   `json:"address"`
	To      []string `json:"to"`
}

// Admin manages mailboxes at a provider that has an API. Adding a domain and
// its DNS records is left to the provider's own pages.
type Admin interface {
	Domains(ctx context.Context) ([]Domain, error)
	Mailboxes(ctx context.Context, domain string) ([]Mailbox, error)
	CreateMailbox(ctx context.Context, domain, local, name, password string) error
	// SetActive switches signing in and receiving on or off.
	SetActive(ctx context.Context, address string, active bool) error
	SetPassword(ctx context.Context, address, password string) error
	DeleteMailbox(ctx context.Context, address string) error
	Aliases(ctx context.Context, domain string) ([]Alias, error)
	CreateAlias(ctx context.Context, domain, local string, to []string) error
	DeleteAlias(ctx context.Context, address string) error
}

// AppPasswords is for providers that can make a second password for one
// mailbox, so ITBox never needs the person's own.
type AppPasswords interface {
	AppPassword(ctx context.Context, address, label string) (string, error)
}

// Error is the provider saying no; Message is fit to show.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

// NewAdmin returns the adapter for a provider, or false if it has none.
func NewAdmin(id, apiURL, user, key string, client *http.Client) (Admin, bool) {
	c := &api{base: strings.TrimRight(apiURL, "/"), client: client}
	switch id {
	case "migadu":
		c.auth = func(r *http.Request) { r.SetBasicAuth(user, key) }
		return &migadu{c}, true
	case "atriomail":
		c.auth = func(r *http.Request) { r.Header.Set("X-API-KEY", key) }
		return &atriomail{c}, true
	}
	return nil, false
}

type api struct {
	base   string
	auth   func(*http.Request)
	client *http.Client
}

func (c *api) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c.auth(req)
	// A redirect must not carry the key somewhere else.
	client := *c.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
	if err != nil {
		return &Error{"The provider could not be reached. Try again."}
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return err
	}
	// 207 is "saved in the panel but not on the mail server": not done.
	if res.StatusCode >= 300 || res.StatusCode == http.StatusMultiStatus {
		return &Error{explain(res.StatusCode, data)}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return &Error{"The provider's answer could not be read."}
	}
	return nil
}

func explain(status int, data []byte) string {
	switch status {
	case http.StatusUnauthorized:
		return "The provider refused the API key. Check it in the settings."
	case http.StatusTooManyRequests:
		return "Too many requests to the provider. Wait a minute and try again."
	}
	var body struct {
		Message string              `json:"message"`
		Err     string              `json:"error"`
		Errors  map[string][]string `json:"errors"`
	}
	_ = json.Unmarshal(data, &body)
	var fields []string
	for _, k := range slices.Sorted(maps.Keys(body.Errors)) {
		fields = append(fields, body.Errors[k]...)
	}
	text := strings.Join(fields, " ")
	if text == "" {
		text = body.Message
	}
	if text == "" {
		text = body.Err
	}
	if text == "" {
		text = http.StatusText(status)
	}
	if len(text) > 300 {
		text = strings.ToValidUTF8(text[:300], "")
	}
	return "The provider said: " + text
}
