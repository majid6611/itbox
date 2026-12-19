package api

import (
	"context"
	"encoding/base64"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"it-platform/backend/internal/carddavclient"
	"it-platform/backend/internal/radicalefs"
)

// bootstrapContacts runs once, right after contacts-radicale's container
// starts — same shape as bootstrapCalendar: wait for the module to reach
// "running" (its generated service_password only exists once it does),
// then seed Radicale's two internal accounts and the shared company
// address book.
func (s *Server) bootstrapContacts(ctx context.Context) {
	deadline := time.Now().Add(2 * time.Minute)
	var config map[string]string
	for time.Now().Before(deadline) {
		st, ok, err := s.Modules.GetInstalled(ctx, "contacts-radicale")
		if err == nil && ok && st.Status == "running" {
			config = st.Config
			break
		}
		if !waitForRetry(ctx, 3*time.Second) {
			return
		}
	}
	if config == nil {
		log.Printf("contacts bootstrap: module never reached running, giving up")
		return
	}
	volume := s.Modules.VolumeName("contacts-radicale", "radicale_config")
	container := s.Modules.ContainerName("contacts-radicale", "radicale")
	baseURL := "http://" + s.Modules.ServiceAddr("contacts-radicale", "radicale", 5232)
	if err := radicalefs.BootstrapContacts(ctx, s.Docker, volume, container, baseURL, config["service_password"]); err != nil {
		log.Printf("contacts bootstrap: %v", err)
		return
	}
	log.Printf("contacts bootstrap: complete")
}

// contactsAccess says whether contacts-radicale is installed and running,
// and if so the address and internal service password the backend uses for
// every portal-mediated read/write (never an employee's own login — that
// exists only for phone and desktop contacts apps).
func (s *Server) contactsAccess(ctx context.Context) (baseURL, servicePassword string, available bool, err error) {
	status, ok, err := s.Modules.GetInstalled(ctx, "contacts-radicale")
	if err != nil {
		return "", "", false, err
	}
	if !ok || status.Status != "running" {
		return "", "", false, nil
	}
	servicePassword = status.Config["service_password"]
	if servicePassword == "" {
		return "", "", false, nil
	}
	return "http://" + s.Modules.ServiceAddr("contacts-radicale", "radicale", 5232), servicePassword, true, nil
}

// syncContactsLogin gives a user a Radicale login matching their current
// company password and makes sure their personal address book exists. A
// no-op when contacts-radicale isn't installed.
func (s *Server) syncContactsLogin(ctx context.Context, username, password string) error {
	status, ok, err := s.Modules.GetInstalled(ctx, "contacts-radicale")
	if err != nil {
		return err
	}
	if !ok || status.Status != "running" {
		return nil
	}
	volume := s.Modules.VolumeName("contacts-radicale", "radicale_config")
	container := s.Modules.ContainerName("contacts-radicale", "radicale")
	addr := s.Modules.ServiceAddr("contacts-radicale", "radicale", 5232)
	return radicalefs.SyncContactsUser(ctx, s.Docker, volume, container, "http://"+addr, username, password)
}

// removeContactsLogin revokes a user's contacts login. Their contacts are
// left alone: revoking access isn't deleting data.
func (s *Server) removeContactsLogin(ctx context.Context, username string) error {
	status, ok, err := s.Modules.GetInstalled(ctx, "contacts-radicale")
	if err != nil {
		return err
	}
	if !ok || status.Status != "running" {
		return nil
	}
	volume := s.Modules.VolumeName("contacts-radicale", "radicale_config")
	container := s.Modules.ContainerName("contacts-radicale", "radicale")
	return radicalefs.RemoveUser(ctx, s.Docker, volume, container, username)
}

// ensurePersonalContacts provisions an employee's personal address book at
// login when it's missing (accounts made before the module was installed
// have none, and login is the only moment their password is in hand). One
// cheap PROPFIND once it exists. Silent on failure, like its calendar twin.
func (s *Server) ensurePersonalContacts(ctx context.Context, username, password string) {
	baseURL, servicePassword, available, err := s.contactsAccess(ctx)
	if err != nil || !available {
		return
	}
	exists, err := carddavclient.BookExists(ctx, baseURL, radicalefs.ServiceAccount, servicePassword, radicalefs.PersonalContactsPath(username))
	if err != nil {
		log.Printf("check personal contacts for %s: %v", username, err)
		return
	}
	if exists {
		return
	}
	if err := s.syncContactsLogin(ctx, username, password); err != nil {
		log.Printf("provision personal contacts for %s: %v", username, err)
	}
}

// contactsBookPath maps the API's "company"|"personal" selector to a real
// path. "personal" is always the signed-in employee's own book, taken from
// their session, never from the request.
func contactsBookPath(kind, username string) (string, bool) {
	switch kind {
	case "company":
		return radicalefs.CompanyContactsPath, true
	case "personal":
		return radicalefs.PersonalContactsPath(username), true
	}
	return "", false
}

type ContactOut struct {
	ID           string                       `json:"id"`
	Book         string                       `json:"book"` // "company" or "personal"
	Name         string                       `json:"name"`
	Organization string                       `json:"organization,omitempty"`
	Title        string                       `json:"title,omitempty"`
	Phones       []carddavclient.LabeledValue `json:"phones"`
	Emails       []carddavclient.LabeledValue `json:"emails"`
	Notes        string                       `json:"notes,omitempty"`
	CreatedBy    string                       `json:"created_by,omitempty"`
}

type ContactBody struct {
	Book         string                       `json:"book,omitempty"`
	Name         string                       `json:"name"`
	Organization string                       `json:"organization,omitempty"`
	Title        string                       `json:"title,omitempty"`
	Phones       []carddavclient.LabeledValue `json:"phones,omitempty"`
	Emails       []carddavclient.LabeledValue `json:"emails,omitempty"`
	Notes        string                       `json:"notes,omitempty"`
}

func oneLine(s string) string {
	return strings.TrimSpace(strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(s))
}

func cleanFields(in []carddavclient.LabeledValue, what string) ([]carddavclient.LabeledValue, error) {
	var out []carddavclient.LabeledValue
	for _, f := range in {
		v := oneLine(f.Value)
		if v == "" {
			continue
		}
		if utf8.RuneCountInString(v) > 100 {
			return nil, huma.Error400BadRequest("a " + what + " is too long")
		}
		switch f.Label {
		case "mobile", "work", "home":
		default:
			f.Label = "other"
		}
		out = append(out, carddavclient.LabeledValue{Label: f.Label, Value: v})
	}
	if len(out) > 10 {
		return nil, huma.Error400BadRequest("at most 10 " + what + "s per contact")
	}
	return out, nil
}

// cleanContact turns what an employee submitted into a contact the card
// format can hold: single-line fields (a line break would otherwise end the
// field in the card), sane lengths, a required name.
func cleanContact(b ContactBody) (carddavclient.Contact, error) {
	c := carddavclient.Contact{
		Name: oneLine(b.Name), Organization: oneLine(b.Organization), Title: oneLine(b.Title),
		Notes: strings.TrimSpace(b.Notes),
	}
	if c.Name == "" {
		return c, huma.Error400BadRequest("a name is required")
	}
	for _, v := range []string{c.Name, c.Organization, c.Title} {
		if utf8.RuneCountInString(v) > 200 {
			return c, huma.Error400BadRequest("name, company and job title can be at most 200 characters")
		}
	}
	if utf8.RuneCountInString(c.Notes) > 5000 {
		return c, huma.Error400BadRequest("notes can be at most 5000 characters")
	}
	var err error
	if c.Phones, err = cleanFields(b.Phones, "phone number"); err != nil {
		return c, err
	}
	if c.Emails, err = cleanFields(b.Emails, "email address"); err != nil {
		return c, err
	}
	return c, nil
}

// A contact's id in the API is its file name in the address book, encoded
// so it is always safe in an address (a contacts app may name the file
// anything, including spaces or slashes).
func encodeContactID(id string) string { return base64.RawURLEncoding.EncodeToString([]byte(id)) }

func decodeContactID(s string) (string, bool) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || !carddavclient.ValidID(string(b)) {
		return "", false
	}
	return string(b), true
}

func contactOut(c carddavclient.Contact, book string) ContactOut {
	out := ContactOut{
		ID: encodeContactID(c.ID), Book: book, Name: c.Name, Organization: c.Organization, Title: c.Title,
		Phones: c.Phones, Emails: c.Emails, Notes: c.Notes, CreatedBy: c.CreatedBy,
	}
	if out.Phones == nil {
		out.Phones = []carddavclient.LabeledValue{}
	}
	if out.Emails == nil {
		out.Emails = []carddavclient.LabeledValue{}
	}
	return out
}

type PortalSessionInput struct {
	SessionToken string `cookie:"itp_employee_session"`
}

type ListContactsOutput struct {
	Body struct {
		Available bool         `json:"available"`
		Contacts  []ContactOut `json:"contacts"`
	}
}

type CreateContactInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	Body         ContactBody
}

type CreateContactOutput struct {
	Body struct {
		ID string `json:"id"`
	}
}

type ContactRefInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	Book         string `path:"book"`
	ID           string `path:"id"`
}

type UpdateContactInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	Book         string `path:"book"`
	ID           string `path:"id"`
	Body         ContactBody
}

func registerContacts(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "list-contacts",
		Method:      "GET",
		Path:        "/api/portal/contacts",
		Summary:     "List the company address book and the employee's own personal address book",
	}, func(ctx context.Context, in *PortalSessionInput) (*ListContactsOutput, error) {
		username, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		out := &ListContactsOutput{}
		out.Body.Contacts = []ContactOut{}
		baseURL, password, available, err := s.contactsAccess(ctx)
		if err != nil {
			return nil, internalError("check contacts module", err)
		}
		out.Body.Available = available
		if !available {
			return out, nil
		}
		for _, book := range []string{"company", "personal"} {
			path, _ := contactsBookPath(book, username)
			contacts, err := carddavclient.List(ctx, baseURL, radicalefs.ServiceAccount, password, path)
			if err != nil {
				return nil, internalError("list "+book+" contacts", err)
			}
			for _, c := range contacts {
				out.Body.Contacts = append(out.Body.Contacts, contactOut(c, book))
			}
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "create-contact",
		Method:      "POST",
		Path:        "/api/portal/contacts",
		Summary:     "Add a contact to the company or the employee's own address book",
	}, func(ctx context.Context, in *CreateContactInput) (*CreateContactOutput, error) {
		username, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		baseURL, password, available, err := s.contactsAccess(ctx)
		if err != nil {
			return nil, internalError("check contacts module", err)
		}
		if !available {
			return nil, huma.Error400BadRequest("the Contacts module isn't available")
		}
		path, ok := contactsBookPath(in.Body.Book, username)
		if !ok {
			return nil, huma.Error400BadRequest(`book must be "company" or "personal"`)
		}
		c, err := cleanContact(in.Body)
		if err != nil {
			return nil, err
		}
		c.UID = uuid.NewString()
		c.ID = c.UID
		c.CreatedBy = username
		if err := carddavclient.Put(ctx, baseURL, radicalefs.ServiceAccount, password, path, c); err != nil {
			return nil, internalError("create contact", err)
		}
		out := &CreateContactOutput{}
		out.Body.ID = encodeContactID(c.ID)
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "update-contact",
		Method:      "PATCH",
		Path:        "/api/portal/contacts/{book}/{id}",
		Summary:     "Change a contact",
	}, func(ctx context.Context, in *UpdateContactInput) (*ModuleActionOutput, error) {
		username, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		baseURL, password, available, err := s.contactsAccess(ctx)
		if err != nil {
			return nil, internalError("check contacts module", err)
		}
		if !available {
			return nil, huma.Error400BadRequest("the Contacts module isn't available")
		}
		path, ok := contactsBookPath(in.Book, username)
		if !ok {
			return nil, huma.Error400BadRequest(`book must be "company" or "personal"`)
		}
		id, ok := decodeContactID(in.ID)
		if !ok {
			return nil, huma.Error404NotFound("no such contact")
		}
		existing, err := carddavclient.Get(ctx, baseURL, radicalefs.ServiceAccount, password, path, id)
		if err != nil {
			return nil, internalError("look up contact", err)
		}
		if existing == nil {
			return nil, huma.Error404NotFound("no such contact")
		}
		c, err := cleanContact(in.Body)
		if err != nil {
			return nil, err
		}
		c.ID = id
		if err := carddavclient.Put(ctx, baseURL, radicalefs.ServiceAccount, password, path, c); err != nil {
			return nil, internalError("save contact", err)
		}
		out := &ModuleActionOutput{}
		out.Body.Success = true
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "delete-contact",
		Method:      "DELETE",
		Path:        "/api/portal/contacts/{book}/{id}",
		Summary:     "Delete a contact",
	}, func(ctx context.Context, in *ContactRefInput) (*ModuleActionOutput, error) {
		username, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		baseURL, password, available, err := s.contactsAccess(ctx)
		if err != nil {
			return nil, internalError("check contacts module", err)
		}
		if !available {
			return nil, huma.Error400BadRequest("the Contacts module isn't available")
		}
		path, ok := contactsBookPath(in.Book, username)
		if !ok {
			return nil, huma.Error400BadRequest(`book must be "company" or "personal"`)
		}
		id, ok := decodeContactID(in.ID)
		if !ok {
			return nil, huma.Error404NotFound("no such contact")
		}
		if err := carddavclient.Delete(ctx, baseURL, radicalefs.ServiceAccount, password, path, id); err != nil {
			return nil, internalError("delete contact", err)
		}
		out := &ModuleActionOutput{}
		out.Body.Success = true
		return out, nil
	})
}
