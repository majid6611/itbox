package app

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"it-platform/email/internal/provider"
)

// The provider's own management, where it has an API. None of this is needed
// to read and send mail.

func (a *App) providerAdmin(ctx context.Context) (provider.Admin, error) {
	s, err := a.settings(ctx)
	if err != nil {
		return nil, err
	}
	if s.apiKey == "" {
		return nil, refuse(http.StatusConflict, "Add your provider's API key first.")
	}
	key, err := a.Box.Open(s.apiKey, apiOwner)
	if err != nil {
		return nil, refuse(http.StatusConflict, "Enter the API key again.")
	}
	admin, ok := provider.NewAdmin(s.Provider, s.APIURL, s.APIUser, key, a.API)
	if !ok {
		return nil, refuse(http.StatusConflict, "Mailboxes of this provider can't be managed from here.")
	}
	return admin, nil
}

// theirs turns the provider's refusal into ours.
func theirs(err error) error {
	var said *provider.Error
	if errors.As(err, &said) {
		return refuse(http.StatusBadGateway, said.Message)
	}
	return err
}

var (
	domainName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
	localPart  = regexp.MustCompile(`^[a-z0-9]([a-z0-9._+-]{0,62}[a-z0-9])?$`)
)

func checkDomain(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if !domainName.MatchString(s) || len(s) > 253 {
		return "", bad("Choose a domain.")
	}
	return s, nil
}

func checkLocal(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if !localPart.MatchString(s) || strings.Contains(s, "..") {
		return "", bad("Use letters, numbers, dots and dashes before the @.")
	}
	return s, nil
}

func checkAddress(s string) (string, error) {
	s, err := address(s)
	if err != nil {
		return "", err
	}
	local, domain, _ := strings.Cut(s, "@")
	if _, err := checkLocal(local); err != nil {
		return "", err
	}
	if _, err := checkDomain(domain); err != nil {
		return "", bad("That is not an email address.")
	}
	return s, nil
}

func checkPassword(s string) error {
	if len(s) < 10 || len(s) > 200 {
		return bad("A mail password needs at least 10 characters.")
	}
	return nil
}

func (a *App) providerRoutes(adm func(string, func(*http.Request) (any, error))) {
	// with runs a handler that needs the provider's API.
	with := func(h func(*http.Request, provider.Admin) (any, error)) func(*http.Request) (any, error) {
		return func(r *http.Request) (any, error) {
			admin, err := a.providerAdmin(r.Context())
			if err != nil {
				return nil, err
			}
			out, err := h(r, admin)
			return out, theirs(err)
		}
	}
	adm("GET /domains", with(func(r *http.Request, p provider.Admin) (any, error) { return p.Domains(r.Context()) }))
	adm("GET /mailboxes", with(func(r *http.Request, p provider.Admin) (any, error) {
		domain, err := checkDomain(r.URL.Query().Get("domain"))
		if err != nil {
			return nil, err
		}
		return p.Mailboxes(r.Context(), domain)
	}))
	adm("GET /aliases", with(func(r *http.Request, p provider.Admin) (any, error) {
		domain, err := checkDomain(r.URL.Query().Get("domain"))
		if err != nil {
			return nil, err
		}
		return p.Aliases(r.Context(), domain)
	}))
	adm("POST /mailboxes", with(a.createMailbox))
	adm("PATCH /mailboxes", with(a.changeMailbox))
	adm("DELETE /mailboxes", with(a.deleteMailbox))
	adm("POST /aliases", with(func(r *http.Request, p provider.Admin) (any, error) {
		var in struct{ Domain, Local, To string }
		if err := read(r, &in); err != nil {
			return nil, err
		}
		domain, err := checkDomain(in.Domain)
		if err != nil {
			return nil, err
		}
		local, err := checkLocal(in.Local)
		if err != nil {
			return nil, err
		}
		to, err := recipients(in.To)
		if err != nil || len(to) == 0 {
			return nil, bad("Say which addresses receive the mail.")
		}
		var list []string
		for _, v := range to {
			list = append(list, v.Email)
		}
		return nil, p.CreateAlias(r.Context(), domain, local, list)
	}))
	adm("DELETE /aliases", with(func(r *http.Request, p provider.Admin) (any, error) {
		addr, err := checkAddress(r.URL.Query().Get("address"))
		if err != nil {
			return nil, err
		}
		return nil, p.DeleteAlias(r.Context(), addr)
	}))
	adm("POST /assign", a.assign)
}

func (a *App) person(ctx context.Context, name string) (string, error) {
	people, err := a.People(ctx)
	if err != nil {
		return "", refuse(http.StatusServiceUnavailable, "The list of people can't be read right now.")
	}
	name = strings.ToLower(strings.TrimSpace(name))
	if !slices.ContainsFunc(people, func(p string) bool { return strings.EqualFold(p, name) }) {
		return "", bad("Choose a person.")
	}
	return name, nil
}

// give connects a mailbox to a person. With no password, a provider that has
// app passwords makes one; theirs stays unknown to ITBox.
func (a *App) give(ctx context.Context, person, addr, name, password string) error {
	if password == "" {
		p, err := a.providerAdmin(ctx)
		if err != nil {
			return err
		}
		maker, ok := p.(provider.AppPasswords)
		if !ok {
			return bad("Enter the mailbox password.")
		}
		password, err = maker.AppPassword(ctx, addr, "ITBox "+person+" "+strconv.FormatInt(time.Now().Unix(), 10))
		if err != nil {
			return theirs(err)
		}
	}
	if err := a.check(ctx, addr, password); err != nil {
		return err
	}
	_, err := a.addAccount(ctx, person, addr, name, password)
	return err
}

func (a *App) assign(r *http.Request) (any, error) {
	var in struct{ Person, Address, Name, Password string }
	if err := read(r, &in); err != nil {
		return nil, err
	}
	person, err := a.person(r.Context(), in.Person)
	if err != nil {
		return nil, err
	}
	addr, err := address(in.Address)
	if err != nil {
		return nil, err
	}
	return nil, a.give(r.Context(), person, addr, in.Name, in.Password)
}

func (a *App) createMailbox(r *http.Request, p provider.Admin) (any, error) {
	var in struct{ Domain, Local, Name, Password, Person string }
	if err := read(r, &in); err != nil {
		return nil, err
	}
	ctx := r.Context()
	domain, err := checkDomain(in.Domain)
	if err != nil {
		return nil, err
	}
	local, err := checkLocal(in.Local)
	if err != nil {
		return nil, err
	}
	if err := checkPassword(in.Password); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > 200 {
		return nil, bad("Enter a name.")
	}
	person := ""
	if in.Person != "" {
		if person, err = a.person(ctx, in.Person); err != nil {
			return nil, err
		}
	}
	if err := p.CreateMailbox(ctx, domain, local, name, in.Password); err != nil {
		return nil, err
	}
	if person == "" {
		return map[string]string{}, nil
	}
	password := in.Password
	if _, ok := p.(provider.AppPasswords); ok {
		password = ""
	}
	// The mailbox exists now; say so if only the connecting failed.
	if err := a.give(ctx, person, local+"@"+domain, name, password); err != nil {
		return map[string]string{"warning": "not_connected"}, nil
	}
	return map[string]string{}, nil
}

func (a *App) accountsFor(ctx context.Context, addr string) ([]account, error) {
	return a.accounts(ctx, `WHERE address = $1`, addr)
}

func (a *App) changeMailbox(r *http.Request, p provider.Admin) (any, error) {
	var in struct {
		Address  string
		Active   *bool
		Password string
	}
	if err := read(r, &in); err != nil {
		return nil, err
	}
	addr, err := checkAddress(in.Address)
	if err != nil {
		return nil, err
	}
	if in.Password != "" {
		if err := checkPassword(in.Password); err != nil {
			return nil, err
		}
		if err := p.SetPassword(r.Context(), addr, in.Password); err != nil {
			return nil, err
		}
	}
	if in.Active != nil {
		return nil, p.SetActive(r.Context(), addr, *in.Active)
	}
	return nil, nil
}

func (a *App) deleteMailbox(r *http.Request, p provider.Admin) (any, error) {
	addr, err := checkAddress(r.URL.Query().Get("address"))
	if err != nil {
		return nil, err
	}
	if err := p.DeleteMailbox(r.Context(), addr); err != nil {
		return nil, err
	}
	// The mail is gone at the provider; the copies here go with it.
	accounts, err := a.accountsFor(r.Context(), addr)
	if err != nil {
		return nil, err
	}
	for _, acc := range accounts {
		if err := a.forget(r.Context(), acc.ID); err != nil {
			return nil, err
		}
	}
	return nil, nil
}
