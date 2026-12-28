package provider

import (
	"context"
	"math"
	"net/url"
	"strings"
)

// Migadu's API: https://migadu.com/api/ (they call it early beta). The list
// wrappers ({"mailboxes": [...]}) are not spelled out there: verify with a
// real account.
type migadu struct{ *api }

func mailboxes(domain string) string { return "/domains/" + url.PathEscape(domain) + "/mailboxes" }

func one(address string) string {
	local, domain, _ := strings.Cut(address, "@")
	return mailboxes(domain) + "/" + url.PathEscape(local)
}

func (m *migadu) Domains(ctx context.Context) ([]Domain, error) {
	var out struct {
		Domains []struct{ Name, State string }
	}
	if err := m.do(ctx, "GET", "/domains", nil, &out); err != nil {
		return nil, err
	}
	list := []Domain{}
	for _, d := range out.Domains {
		list = append(list, Domain{d.Name, d.State})
	}
	return list, nil
}

func (m *migadu) Mailboxes(ctx context.Context, domain string) ([]Mailbox, error) {
	var out struct {
		Mailboxes []struct {
			Address string  `json:"address"`
			Name    string  `json:"name"`
			Receive bool    `json:"may_receive"`
			IMAP    bool    `json:"may_access_imap"`
			Used    float64 `json:"storage_usage"` // GB
		} `json:"mailboxes"`
	}
	if err := m.do(ctx, "GET", mailboxes(domain), nil, &out); err != nil {
		return nil, err
	}
	list := []Mailbox{}
	for _, b := range out.Mailboxes {
		list = append(list, Mailbox{Address: b.Address, Name: b.Name, Active: b.Receive || b.IMAP, UsedMB: int64(math.Round(b.Used * 1024))})
	}
	return list, nil
}

func (m *migadu) CreateMailbox(ctx context.Context, domain, local, name, password string) error {
	return m.do(ctx, "POST", mailboxes(domain), map[string]string{"local_part": local, "name": name, "password": password}, nil)
}

func (m *migadu) SetActive(ctx context.Context, address string, active bool) error {
	return m.do(ctx, "PUT", one(address), map[string]bool{"may_send": active, "may_receive": active, "may_access_imap": active, "may_access_pop3": active}, nil)
}

func (m *migadu) SetPassword(ctx context.Context, address, password string) error {
	return m.do(ctx, "PUT", one(address), map[string]string{"password": password}, nil)
}

func (m *migadu) DeleteMailbox(ctx context.Context, address string) error {
	return m.do(ctx, "DELETE", one(address), nil, nil)
}

func (m *migadu) Aliases(ctx context.Context, domain string) ([]Alias, error) {
	var out struct {
		Aliases []struct {
			Address      string   `json:"address"`
			Destinations []string `json:"destinations"`
		} `json:"aliases"`
	}
	if err := m.do(ctx, "GET", "/domains/"+url.PathEscape(domain)+"/aliases", nil, &out); err != nil {
		return nil, err
	}
	list := []Alias{}
	for _, a := range out.Aliases {
		list = append(list, Alias{a.Address, a.Destinations})
	}
	return list, nil
}

func (m *migadu) CreateAlias(ctx context.Context, domain, local string, to []string) error {
	return m.do(ctx, "POST", "/domains/"+url.PathEscape(domain)+"/aliases",
		map[string]string{"local_part": local, "destinations": strings.Join(to, ",")}, nil)
}

func (m *migadu) DeleteAlias(ctx context.Context, address string) error {
	local, domain, _ := strings.Cut(address, "@")
	return m.do(ctx, "DELETE", "/domains/"+url.PathEscape(domain)+"/aliases/"+url.PathEscape(local), nil, nil)
}
