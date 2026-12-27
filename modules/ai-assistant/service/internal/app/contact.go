package app

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Turning a sentence in the chat into a contact ready to be saved. Nothing is
// saved here: the page shows it with a Save button, and saving goes through the
// platform's own contacts route with the person's session.
//
// A small model can invent things, so phone numbers and email addresses are
// taken from the sentence by ordinary code, and a name or company the model
// gives is dropped unless the person typed it.

type contact struct {
	Name         string   `json:"name"`
	Organization string   `json:"organization,omitempty"`
	Title        string   `json:"title,omitempty"`
	Phones       []string `json:"phones"`
	Emails       []string `json:"emails"`
	Book         string   `json:"book"` // personal or company
}

var (
	emailPattern = regexp.MustCompile(`[\p{L}\p{N}._%+-]+@[\p{L}\p{N}.-]+\.\p{L}{2,}`)
	phonePattern = regexp.MustCompile(`\+?\(?\p{Nd}[\p{Nd} ().-]{4,}\p{Nd}`)
	datePattern  = regexp.MustCompile(`^\(?(19|20)\p{Nd}\p{Nd}[-.]\p{Nd}{1,2}[-.]\p{Nd}{1,2}$`)
	addWords     = regexp.MustCompile(`(?i)\b(add|save|create|store|register|keep|put|note|new)\b`)
	contactWords = regexp.MustCompile(`(?i)\b(contacts?|address ?book|phone|number|email)\b`)
	companyBook  = regexp.MustCompile(`(?i)\b(company|shared|everyone'?s?|team|office)('s)? (contacts?|address ?book|list)\b|\bfor everyone\b`)
)

func emailsIn(s string) []string { return unique(emailPattern.FindAllString(s, -1)) }

func phonesIn(s string) []string {
	var out []string
	for _, p := range phonePattern.FindAllString(emailPattern.ReplaceAllString(s, " "), -1) {
		digits := 0
		for _, r := range p {
			if unicode.IsDigit(r) {
				digits++
			}
		}
		p = strings.TrimSpace(p)
		if digits >= 6 && digits <= 16 && !datePattern.MatchString(p) {
			out = append(out, p)
		}
	}
	return unique(out)
}

func unique(in []string) []string {
	out := []string{}
	for _, v := range in {
		if !slices.Contains(out, v) && len(out) < 5 {
			out = append(out, v)
		}
	}
	return out
}

// mightBeContact keeps ordinary questions away from the extra model call.
func mightBeContact(s string) bool {
	return len(emailsIn(s)) > 0 || len(phonesIn(s)) > 0 || (addWords.MatchString(s) && contactWords.MatchString(s))
}

func wordsOf(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r)
	})
}

// typed returns value only if every word of it is in what the person wrote.
// An e-mail address does not count: it is no company or job title.
func typed(value, text string) string {
	said := wordsOf(emailPattern.ReplaceAllString(text, " "))
	words := wordsOf(value)
	for _, w := range words {
		if !slices.Contains(said, w) {
			return ""
		}
	}
	if len(words) == 0 || len([]rune(value)) > 100 {
		return ""
	}
	value = strings.Join(strings.Fields(value), " ")
	if value == strings.ToLower(value) { // "sara ahmadi" is saved as "Sara Ahmadi"
		parts := strings.Fields(value)
		for i, p := range parts {
			r := []rune(p)
			r[0] = unicode.ToUpper(r[0])
			parts[i] = string(r)
		}
		value = strings.Join(parts, " ")
	}
	return value
}

const contactPrompt = `Decide whether the person wants a contact saved in their address book. ` +
	`wants_contact is true when they ask to add or save a person or business, or tell you someone's new phone number or email to keep. ` +
	`It is false for questions, for asking what a number is, and for anything else. ` +
	`Fill name, organization and job title only with words from their message; leave a field empty if they did not say it. ` +
	`The organization is where the contact works, not part of the name.`

// Written out, not built from a map: the model fills the fields in the order
// given, and a map would be sent alphabetically, naming before deciding.
var contactSchema = json.RawMessage(`{"type":"object","properties":{` +
	`"wants_contact":{"type":"boolean"},"name":{"type":"string"},"organization":{"type":"string"},"title":{"type":"string"}},` +
	`"required":["wants_contact","name","organization","title"]}`)

// readContact returns the contact a message asks to save, or nil.
func (a *App) readContact(ctx context.Context, tag, text string) (*contact, error) {
	out, err := a.generateAs(ctx, tag, []message{{"system", contactPrompt}, {"user", text}}, 200, contactSchema)
	if err != nil {
		return nil, err
	}
	var got struct {
		Wants        bool `json:"wants_contact"`
		Name         string
		Organization string
		Title        string
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || !got.Wants {
		return nil, nil // not understood is treated as an ordinary message
	}
	c := &contact{
		Name: typed(got.Name, text), Organization: typed(got.Organization, text), Title: typed(got.Title, text),
		Phones: phonesIn(text), Emails: emailsIn(text), Book: "personal",
	}
	if companyBook.MatchString(text) {
		c.Book = "company"
	}
	return c, nil
}

// pages asks the platform which pages this person has that the chat can add to.
func (a *App) pages(r *http.Request) (contacts, calendar, tasks bool) {
	var page struct {
		Contacts bool            `json:"contacts_available"`
		Calendar bool            `json:"calendar_available"`
		Modules  map[string]bool `json:"modules"`
	}
	status, err := a.asPerson(r, employeeCookie, a.Platform+"/api/portal/modules", &page)
	if err != nil || status != http.StatusOK {
		return false, false, false
	}
	return page.Contacts, page.Calendar, page.Modules["tasks"]
}
