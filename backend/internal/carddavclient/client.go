// Package carddavclient wraps the contacts-radicale module's CardDAV engine
// (Radicale) for the few operations this platform's own contacts page
// needs: list the contacts in an address book, create or update one,
// delete one, and create an address book. Built on go-webdav's CardDAV
// client and go-vcard, like caldavclient is on go-webdav's CalDAV client.
//
// A contact made in a phone's contacts app can hold much more than this
// page shows (photo, addresses, birthday, several phone numbers). Saving
// from the portal only replaces the fields the portal edits and keeps every
// other line of the card as it was.
package carddavclient

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/emersion/go-vcard"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/carddav"
)

// LabeledValue is one phone number or email address with a short label
// ("mobile", "work", "home" or "other").
type LabeledValue struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// Contact is what the portal shows and edits.
type Contact struct {
	// ID names the card's file in the address book. It is what the portal
	// uses to find a contact again. Cards made by this portal use their UID
	// as ID, but a contacts app may name the file anything, so the two can
	// differ.
	ID           string
	UID          string
	Name         string // the full display name
	Organization string
	Title        string
	Phones       []LabeledValue
	Emails       []LabeledValue
	Notes        string
	CreatedBy    string
}

// propCreatedBy records which employee added a contact in the portal.
const propCreatedBy = "X-ITBOX-CREATED-BY"

func newHTTPClient(username, password string) *http.Client {
	return &http.Client{Transport: basicAuthTransport{username: username, password: password}, Timeout: 60 * time.Second}
}

type basicAuthTransport struct{ username, password string }

func (t basicAuthTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req.SetBasicAuth(t.username, t.password)
	return http.DefaultTransport.RoundTrip(req)
}

func newClient(baseURL, username, password string) (*carddav.Client, error) {
	hc := webdav.HTTPClientWithBasicAuth(newHTTPClient(username, password), username, password)
	return carddav.NewClient(hc, baseURL)
}

func isNotFound(err error) bool { return err != nil && strings.HasPrefix(err.Error(), "404 ") }

// BookExists checks whether an address book is already there: one PROPFIND,
// no write, so it is cheap to ask at every login.
func BookExists(ctx context.Context, baseURL, authUser, authPass, bookPath string) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, "PROPFIND", baseURL+bookPath, nil)
	if err != nil {
		return false, fmt.Errorf("build propfind request: %w", err)
	}
	req.Header.Set("Depth", "0")
	resp, err := newHTTPClient(authUser, authPass).Do(req)
	if err != nil {
		return false, fmt.Errorf("propfind %s: %w", bookPath, err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusMultiStatus, http.StatusOK:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	default:
		return false, fmt.Errorf("propfind %s: unexpected status %d", bookPath, resp.StatusCode)
	}
}

const mkBookBody = `<?xml version="1.0" encoding="UTF-8" ?>
<mkcol xmlns="DAV:" xmlns:CR="urn:ietf:params:xml:ns:carddav"><set><prop><resourcetype><collection/><CR:addressbook/></resourcetype><displayname>%s</displayname></prop></set></mkcol>`

// EnsureBookAsOwner creates an address book, signing in AS the collection's
// own owner: Radicale only lets a user create collections inside their own
// home (see caldavclient.EnsureCalendarAsOwner). Radicale answers 405 when
// the book is already there, which counts as success here.
func EnsureBookAsOwner(ctx context.Context, baseURL, username, password, bookPath, displayName string) error {
	body := fmt.Sprintf(mkBookBody, xmlEscape(displayName))
	req, err := http.NewRequestWithContext(ctx, "MKCOL", baseURL+bookPath, strings.NewReader(body))
	if err != nil {
		return fmt.Errorf("build mkcol request: %w", err)
	}
	req.Header.Set("Content-Type", "application/xml")
	resp, err := newHTTPClient(username, password).Do(req)
	if err != nil {
		return fmt.Errorf("mkcol %s: %w", bookPath, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusCreated || resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusConflict {
		return nil
	}
	return fmt.Errorf("mkcol %s: unexpected status %d", bookPath, resp.StatusCode)
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// List returns every contact in an address book, sorted by name. A book that
// does not exist yet reads as empty.
func List(ctx context.Context, baseURL, authUser, authPass, bookPath string) ([]Contact, error) {
	objs, err := listObjects(ctx, baseURL, authUser, authPass, bookPath)
	if err != nil {
		return nil, err
	}
	out := make([]Contact, 0, len(objs))
	for _, o := range objs {
		c := FromCard(o.Card)
		c.ID = idFromPath(o.Path)
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if a != b {
			return a < b
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func listObjects(ctx context.Context, baseURL, authUser, authPass, bookPath string) ([]carddav.AddressObject, error) {
	client, err := newClient(baseURL, authUser, authPass)
	if err != nil {
		return nil, err
	}
	objs, err := client.QueryAddressBook(ctx, bookPath, &carddav.AddressBookQuery{
		DataRequest: carddav.AddressDataRequest{AllProp: true},
	})
	if err != nil {
		if isNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("query address book %s: %w", bookPath, err)
	}
	var out []carddav.AddressObject
	for _, o := range objs {
		if o.Card != nil {
			out = append(out, o)
		}
	}
	return out, nil
}

// Get returns one contact, or nil when it is not there.
func Get(ctx context.Context, baseURL, authUser, authPass, bookPath, id string) (*Contact, error) {
	card, err := getCard(ctx, baseURL, authUser, authPass, bookPath, id)
	if err != nil || card == nil {
		return nil, err
	}
	c := FromCard(card)
	c.ID = id
	return &c, nil
}

func getCard(ctx context.Context, baseURL, authUser, authPass, bookPath, id string) (vcard.Card, error) {
	client, err := newClient(baseURL, authUser, authPass)
	if err != nil {
		return nil, err
	}
	obj, err := client.GetAddressObject(ctx, objectPath(bookPath, id))
	if err != nil {
		if isNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("get contact %s: %w", id, err)
	}
	return obj.Card, nil
}

// objectPath is a card's address as a plain path: the WebDAV library does
// its own percent-encoding. objectURLPath is the same for a request built by
// hand.
func objectPath(bookPath, id string) string { return bookPath + id + ".vcf" }

func objectURLPath(bookPath, id string) string { return bookPath + url.PathEscape(id) + ".vcf" }

// idFromPath is the file name, without ".vcf", of a card's address as the
// library reports it (already decoded).
func idFromPath(p string) string { return strings.TrimSuffix(path.Base(p), ".vcf") }

// ValidID rejects an id that could point anywhere but one card in the book.
func ValidID(id string) bool {
	return id != "" && len(id) <= 300 && id != "." && id != ".." && !strings.ContainsAny(id, "/\\\x00")
}

// Put saves a contact. When it already exists, only the fields the portal
// edits are replaced; everything else on the card is kept.
func Put(ctx context.Context, baseURL, authUser, authPass, bookPath string, c Contact) error {
	existing, err := getCard(ctx, baseURL, authUser, authPass, bookPath, c.ID)
	if err != nil {
		return err
	}
	card := ToCard(c, existing)
	client, err := newClient(baseURL, authUser, authPass)
	if err != nil {
		return err
	}
	if _, err := client.PutAddressObject(ctx, objectPath(bookPath, c.ID), card); err != nil {
		return fmt.Errorf("put contact %s: %w", c.ID, err)
	}
	return nil
}

// Delete removes a contact. One that is already gone is not an error.
func Delete(ctx context.Context, baseURL, authUser, authPass, bookPath, id string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, baseURL+objectURLPath(bookPath, id), nil)
	if err != nil {
		return fmt.Errorf("build delete request: %w", err)
	}
	resp, err := newHTTPClient(authUser, authPass).Do(req)
	if err != nil {
		return fmt.Errorf("delete contact %s: %w", id, err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusNoContent, http.StatusNotFound:
		return nil
	}
	return fmt.Errorf("delete contact %s: unexpected status %d", id, resp.StatusCode)
}

// labelOf turns a vCard TYPE parameter into the portal's short label.
func labelOf(f *vcard.Field) string {
	for _, t := range f.Params.Types() {
		switch strings.ToLower(t) {
		case "cell", "mobile", "iphone":
			return "mobile"
		case "work":
			return "work"
		case "home":
			return "home"
		}
	}
	return "other"
}

func typeParam(label string) vcard.Params {
	switch label {
	case "mobile":
		return vcard.Params{vcard.ParamType: {"CELL"}}
	case "work", "home":
		return vcard.Params{vcard.ParamType: {strings.ToUpper(label)}}
	}
	return nil
}

// FromCard reads the fields the portal shows from a vCard. A card with no
// full name still gets a readable one from its structured name, company or
// first phone/email, so nothing shows up blank.
func FromCard(card vcard.Card) Contact {
	c := Contact{
		UID:          card.Value(vcard.FieldUID),
		Name:         strings.TrimSpace(card.PreferredValue(vcard.FieldFormattedName)),
		Organization: strings.TrimSpace(card.Value(vcard.FieldOrganization)),
		Title:        strings.TrimSpace(card.Value(vcard.FieldTitle)),
		Notes:        card.Value(vcard.FieldNote),
	}
	if f := card.Get(propCreatedBy); f != nil {
		c.CreatedBy = f.Value
	}
	for _, f := range card[vcard.FieldTelephone] {
		if v := strings.TrimSpace(f.Value); v != "" {
			c.Phones = append(c.Phones, LabeledValue{Label: labelOf(f), Value: v})
		}
	}
	for _, f := range card[vcard.FieldEmail] {
		if v := strings.TrimSpace(f.Value); v != "" {
			c.Emails = append(c.Emails, LabeledValue{Label: labelOf(f), Value: v})
		}
	}
	if c.Name == "" {
		if n := card.Name(); n != nil {
			c.Name = strings.TrimSpace(strings.Join([]string{n.GivenName, n.FamilyName}, " "))
		}
	}
	if c.Name == "" {
		c.Name = c.Organization
	}
	if c.Name == "" && len(c.Emails) > 0 {
		c.Name = c.Emails[0].Value
	}
	if c.Name == "" && len(c.Phones) > 0 {
		c.Name = c.Phones[0].Value
	}
	return c
}

// ToCard writes the contact into a vCard, starting from the card already
// stored (when there is one) so the lines the portal does not edit stay.
func ToCard(c Contact, existing vcard.Card) vcard.Card {
	card := existing
	if card == nil {
		card = vcard.Card{}
	}
	for _, name := range []string{vcard.FieldFormattedName, vcard.FieldName, vcard.FieldOrganization, vcard.FieldTitle, vcard.FieldTelephone, vcard.FieldEmail, vcard.FieldNote} {
		delete(card, name)
	}
	// vCard 3.0 is what every phone and desktop app reads; a card that
	// already has a version keeps it.
	if card.Value(vcard.FieldVersion) == "" {
		card.SetValue(vcard.FieldVersion, "3.0")
	}
	if card.Value(vcard.FieldUID) == "" {
		card.SetValue(vcard.FieldUID, c.UID)
	}
	card.SetValue(vcard.FieldFormattedName, c.Name)
	// A structured name is mandatory in vCard 3 and many apps want it: put
	// the last word as family name and the rest as given name.
	given, family := c.Name, ""
	if i := strings.LastIndex(c.Name, " "); i > 0 {
		given, family = c.Name[:i], c.Name[i+1:]
	}
	card.SetName(&vcard.Name{GivenName: given, FamilyName: family})
	if c.Organization != "" {
		card.SetValue(vcard.FieldOrganization, c.Organization)
	}
	if c.Title != "" {
		card.SetValue(vcard.FieldTitle, c.Title)
	}
	for _, p := range c.Phones {
		card.Add(vcard.FieldTelephone, &vcard.Field{Value: p.Value, Params: typeParam(p.Label)})
	}
	for _, e := range c.Emails {
		card.Add(vcard.FieldEmail, &vcard.Field{Value: e.Value, Params: typeParam(e.Label)})
	}
	if c.Notes != "" {
		card.SetValue(vcard.FieldNote, c.Notes)
	}
	if c.CreatedBy != "" && card.Get(propCreatedBy) == nil {
		card.SetValue(propCreatedBy, c.CreatedBy)
	}
	return card
}

// Encode renders a card for tests and debugging.
func Encode(card vcard.Card) string {
	var b bytes.Buffer
	_ = vcard.NewEncoder(&b).Encode(card)
	return b.String()
}
