// Package provider holds what differs between mail companies. Reading and
// sending mail is the same everywhere (IMAP and SMTP); a preset only names the
// servers. Managing mailboxes is different for each, so that is an optional
// adapter behind the Admin interface. Adding a provider means adding a preset
// here and, if it has an API, one file implementing Admin.
package provider

import "slices"

type Server struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	// Security is "tls" (encrypted from the start) or "starttls". There is no
	// unencrypted choice.
	Security string `json:"security"`
}

type Provider struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	IMAP Server `json:"imap"`
	SMTP Server `json:"smtp"`
	// SavesSent: the provider files a copy of what is sent by itself.
	SavesSent bool `json:"-"`
	// APIURL is the default address of the management API; "" means ITBox
	// can't manage this provider's mailboxes.
	APIURL string `json:"api_url,omitempty"`
	// APIUser: the API also needs the account's own email address.
	APIUser bool `json:"api_user,omitempty"`
}

func tls(host string, port int) Server { return Server{Host: host, Port: port, Security: "tls"} }

var all = []Provider{
	{ID: "migadu", Name: "Migadu", IMAP: tls("imap.migadu.com", 993), SMTP: tls("smtp.migadu.com", 465),
		APIURL: "https://api.migadu.com/v1", APIUser: true},
	// Zoho's servers for company domains. Accounts outside the US data centre
	// use .eu, .in and so on; the admin can change the names.
	{ID: "zoho", Name: "Zoho Mail", IMAP: tls("imappro.zoho.com", 993), SMTP: tls("smtppro.zoho.com", 465), SavesSent: true},
	{ID: "atriomail", Name: "Atriomail", IMAP: tls("mail.atriomail.com", 993), SMTP: tls("mail.atriomail.com", 465),
		APIURL: "https://system.atriomail.com/api/v1"},
	{ID: "other", Name: "Other (IMAP and SMTP)", IMAP: tls("", 993), SMTP: tls("", 465)},
}

func All() []Provider { return slices.Clone(all) }

func ByID(id string) (Provider, bool) {
	i := slices.IndexFunc(all, func(p Provider) bool { return p.ID == id })
	if i < 0 {
		return Provider{}, false
	}
	return all[i], true
}
