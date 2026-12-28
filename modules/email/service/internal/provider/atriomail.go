package provider

import (
	"context"
	"net/url"
	"strconv"
	"strings"
)

// Atriomail's API: https://system.atriomail.com/api/documentation. It works
// with numeric ids, so things are looked up by name first.
type atriomail struct{ *api }

// pages reads every page of a list.
func pages[T any](ctx context.Context, c *api, path string, query url.Values) ([]T, error) {
	var all []T
	query.Set("per_page", "100")
	for page := 1; page <= 50; page++ {
		query.Set("page", strconv.Itoa(page))
		var out struct {
			Data []T `json:"data"`
			Meta struct {
				Last int `json:"last_page"`
			} `json:"meta"`
		}
		if err := c.do(ctx, "GET", path+"?"+query.Encode(), nil, &out); err != nil {
			return nil, err
		}
		all = append(all, out.Data...)
		if page >= out.Meta.Last {
			break
		}
	}
	return all, nil
}

type atrioDomain struct {
	ID     int64  `json:"id"`
	Name   string `json:"domain_name"`
	Active bool   `json:"active"`
	State  string `json:"provisioning_state"`
}

type atrioMailbox struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Name     string `json:"name"`
	Domain   string `json:"domain"`
	Active   bool   `json:"active"`
	Quota    int64  `json:"quota"`      // MB
	Used     int64  `json:"quota_used"` // bytes
}

type atrioForwarder struct {
	ID       int64    `json:"id"`
	Address  string   `json:"address"`
	To       []string `json:"goto_array"`
	Domain   string   `json:"domain"`
	CatchAll bool     `json:"is_catch_all"`
}

func (a *atriomail) domains(ctx context.Context) ([]atrioDomain, error) {
	return pages[atrioDomain](ctx, a.api, "/domains", url.Values{})
}

func (a *atriomail) domainID(ctx context.Context, name string) (int64, error) {
	list, err := a.domains(ctx)
	if err != nil {
		return 0, err
	}
	for _, d := range list {
		if strings.EqualFold(d.Name, name) {
			return d.ID, nil
		}
	}
	return 0, &Error{"That domain is not in your account."}
}

// mailbox finds exactly this address; the search also returns near matches.
func (a *atriomail) mailbox(ctx context.Context, address string) (atrioMailbox, error) {
	list, err := pages[atrioMailbox](ctx, a.api, "/mailboxes", url.Values{"search": {address}})
	if err != nil {
		return atrioMailbox{}, err
	}
	for _, b := range list {
		if strings.EqualFold(b.Username, address) {
			return b, nil
		}
	}
	return atrioMailbox{}, &Error{"That mailbox is not in your account."}
}

func mailboxPath(id int64) string { return "/mailboxes/" + strconv.FormatInt(id, 10) }

func (a *atriomail) Domains(ctx context.Context) ([]Domain, error) {
	list, err := a.domains(ctx)
	if err != nil {
		return nil, err
	}
	out := []Domain{}
	for _, d := range list {
		out = append(out, Domain{d.Name, d.State})
	}
	return out, nil
}

func (a *atriomail) Mailboxes(ctx context.Context, domain string) ([]Mailbox, error) {
	id, err := a.domainID(ctx, domain)
	if err != nil {
		return nil, err
	}
	list, err := pages[atrioMailbox](ctx, a.api, "/mailboxes", url.Values{"domain_id": {strconv.FormatInt(id, 10)}})
	if err != nil {
		return nil, err
	}
	out := []Mailbox{}
	for _, b := range list {
		if strings.EqualFold(b.Domain, domain) {
			out = append(out, Mailbox{b.Username, b.Name, b.Active, b.Used >> 20, b.Quota})
		}
	}
	return out, nil
}

func (a *atriomail) CreateMailbox(ctx context.Context, domain, local, name, password string) error {
	id, err := a.domainID(ctx, domain)
	if err != nil {
		return err
	}
	return a.do(ctx, "POST", "/mailboxes", map[string]any{"local_part": local, "domain_id": id, "name": name, "password": password}, nil)
}

func (a *atriomail) update(ctx context.Context, address string, body map[string]any) error {
	b, err := a.mailbox(ctx, address)
	if err != nil {
		return err
	}
	return a.do(ctx, "PUT", mailboxPath(b.ID), body, nil)
}

func (a *atriomail) SetActive(ctx context.Context, address string, active bool) error {
	// Switching off alone leaves open connections working.
	return a.update(ctx, address, map[string]any{"active": active, "revoke_sessions": !active})
}

func (a *atriomail) SetPassword(ctx context.Context, address, password string) error {
	return a.update(ctx, address, map[string]any{"password": password})
}

func (a *atriomail) DeleteMailbox(ctx context.Context, address string) error {
	b, err := a.mailbox(ctx, address)
	if err != nil {
		return err
	}
	return a.do(ctx, "DELETE", mailboxPath(b.ID), nil, nil)
}

func (a *atriomail) AppPassword(ctx context.Context, address, label string) (string, error) {
	b, err := a.mailbox(ctx, address)
	if err != nil {
		return "", err
	}
	var out struct {
		Data struct {
			Password string `json:"password"`
		} `json:"data"`
	}
	err = a.do(ctx, "POST", mailboxPath(b.ID)+"/app-passwords", map[string]any{"name": label, "protocols": []string{"imap", "smtp"}}, &out)
	if err == nil && out.Data.Password == "" {
		err = &Error{"The provider gave no app password."}
	}
	return out.Data.Password, err
}

func (a *atriomail) forwarders(ctx context.Context, domain string) ([]atrioForwarder, error) {
	id, err := a.domainID(ctx, domain)
	if err != nil {
		return nil, err
	}
	return pages[atrioForwarder](ctx, a.api, "/forwarders", url.Values{"domain_id": {strconv.FormatInt(id, 10)}})
}

func (a *atriomail) Aliases(ctx context.Context, domain string) ([]Alias, error) {
	list, err := a.forwarders(ctx, domain)
	if err != nil {
		return nil, err
	}
	out := []Alias{}
	for _, f := range list {
		if !f.CatchAll && strings.EqualFold(f.Domain, domain) {
			out = append(out, Alias{f.Address, f.To})
		}
	}
	return out, nil
}

func (a *atriomail) CreateAlias(ctx context.Context, domain, local string, to []string) error {
	id, err := a.domainID(ctx, domain)
	if err != nil {
		return err
	}
	return a.do(ctx, "POST", "/forwarders", map[string]any{"local_part": local, "domain_id": id, "goto_array": to}, nil)
}

func (a *atriomail) DeleteAlias(ctx context.Context, address string) error {
	_, domain, _ := strings.Cut(address, "@")
	list, err := a.forwarders(ctx, domain)
	if err != nil {
		return err
	}
	for _, f := range list {
		if strings.EqualFold(f.Address, address) {
			return a.do(ctx, "DELETE", "/forwarders/"+strconv.FormatInt(f.ID, 10), nil, nil)
		}
	}
	return &Error{"That alias is not in your account."}
}
