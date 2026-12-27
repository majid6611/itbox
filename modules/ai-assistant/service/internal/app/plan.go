package app

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Turning a sentence in the chat into a calendar event or a task ready to be
// saved. As with contacts, nothing is saved here. The model only says which of
// the two it is and what to call it; the date and time are read by when().

type plan struct {
	Kind  string `json:"kind"` // event or task
	Title string `json:"title"`
	Date  string `json:"date,omitempty"`
	Start string `json:"start,omitempty"`
	End   string `json:"end,omitempty"`
	Book  string `json:"book"` // personal or company calendar
}

var (
	reminder = regexp.MustCompile(`(?i)\bremind me\b|\bdon['’]?t (let me )?forget\b`)
	pastTalk = regexp.MustCompile(`(?i)\b(was|were|went)\b`)
	// "make it 4pm", "move it to Friday": about the card still waiting.
	correction      = regexp.MustCompile(`(?i)^\s*(no,? |actually,? )?(please )?(make|change|move|put|set) (it|that)\b`)
	starts          = regexp.MustCompile(`(?i)^\s*(please |pls )?(schedule|book|set ?up|arrange|plan)\b`)
	planVerbs       = regexp.MustCompile(`(?i)\b(add|save|create|put|make|new|note|schedule|book|set ?up|arrange|plan)\b|\bremind me\b`)
	planWords       = regexp.MustCompile(`(?i)\b(meet|meeting|lunch|appointment|event|calendar|task|to-?do( list)?|card|board|reminder|deadline)\b`)
	companyCalendar = regexp.MustCompile(`(?i)\b(company|shared|everyone'?s?|team|office)('s)? calendar\b|\bfor everyone\b`)
	// Asking about something, undoing it or writing a page: never a card. The
	// model takes these for requests too often to be left to it.
	notAdding = regexp.MustCompile(`(?i)^\s*(please |pls )?((can|could|will) you )?(please )?` +
		`((delete|remove|cancel|move|change|reschedule|send|show|list|find|how|what|when|where|who|why|is|are|do|does|did)\b|` +
		`(add|create|write|make)( a)?( new)?( wiki)? page\b)`)
	command = regexp.MustCompile(`(?i)^\s*(hey,? )?(please |pls )?((can|could|will) you )?(please )?` +
		`(remind me (to |about )?|don['’]?t (let me )?forget (to |about )?|(add|save|create|put|make|schedule|book|set ?up|arrange|plan|note)( me)?( a| an| the)?( new)?( (task|to-?do|reminder|event|card))?( to| for|:)? )`)
	aboutWhere = regexp.MustCompile(`(?i)\b(in|on|to) (my |the |our )?(company |shared |team |office )?(calendar|tasks?|to-?do list|board)\b`)
)

func isQuestion(s string) bool { return strings.ContainsAny(s, "?؟") }

func hasWhen(s string) bool {
	date, start, _, _ := when(s, time.Now().UTC())
	return date != "" || start != ""
}

// mightBePlan keeps ordinary questions and talk away from the extra model call.
func mightBePlan(s string) bool {
	if notAdding.MatchString(s) {
		return false
	}
	if reminder.MatchString(s) {
		return true
	}
	date, start, _, _ := when(s, time.Now().UTC())
	words, dated := planWords.MatchString(s), date != "" || start != ""
	if planVerbs.MatchString(s) && (words || dated) {
		return true
	}
	// Without being asked: a day and a time, or a day and something one plans,
	// unless it is a question or about the past.
	return !isQuestion(s) && !pastTalk.MatchString(s) && (words && dated || date != "" && start != "")
}

// addsTo reports whether a message goes with the unsaved card rather than
// asking for another one.
func addsTo(s string) bool {
	if correction.MatchString(s) {
		return mightBeContact(s) || hasWhen(s)
	}
	if addWords.MatchString(s) || reminder.MatchString(s) || planWords.MatchString(s) || starts.MatchString(s) {
		return false
	}
	return mightBeContact(s) || hasWhen(s) && !isQuestion(s)
}

// called is the model's title if the person typed its words, and otherwise
// what is left of their sentence without the command and the date.
func called(title, text string, today time.Time) string {
	said := wordsOf(text)
	_, _, _, title = when(title, today)
	words := wordsOf(title)
	filler := []string{"a", "an", "the", "to", "with", "for", "of", "on", "about"}
	if len(words) == 0 || slices.ContainsFunc(words, func(w string) bool { return !slices.Contains(said, w) && !slices.Contains(filler, w) }) {
		_, _, _, title = when(command.ReplaceAllString(text, ""), today)
	}
	title = strings.Join(strings.Fields(aboutWhere.ReplaceAllString(title, " ")), " ")
	title = strings.TrimRight(strings.TrimLeft(title, " ,.:;-"), " ,.:;-!")
	for trimmed := ""; trimmed != title; {
		trimmed = title
		for _, w := range []string{" at", " on", " for", " by", " from", " to", " in"} {
			title = strings.TrimSuffix(title, w)
		}
		title = strings.TrimRight(title, " ,")
	}
	r := []rune(cut(title, 200))
	if len(r) > 0 {
		r[0] = unicode.ToUpper(r[0])
	}
	return string(r)
}

const planPrompt = `Decide what the person wants added. ` +
	`kind is "event" when they want something put in a calendar: a meeting, an appointment, a visit, or time booked. ` +
	`kind is "task" when they want a to-do, a task or a reminder to do something. ` +
	`kind is "none" for questions and for anything else, including requests to delete, move, cancel or send something, ` +
	`to save a contact, or to write a wiki page. ` +
	`title is a few words from their message saying what it is, without the date or time.`

var planSchema = json.RawMessage(`{"type":"object","properties":{` +
	`"kind":{"type":"string","enum":["event","task","none"]},"title":{"type":"string"}},"required":["kind","title"]}`)

// readPlan returns the event or task a message asks for, or nil. today is the
// date where the person is; calendar and tasks say what they can use.
func (a *App) readPlan(ctx context.Context, tag, text string, today time.Time, calendar, tasks bool) (*plan, error) {
	// What it is comes from the request itself; later lines only move the date
	// or time, and shown to the model they cost the title its detail.
	first, _, _ := strings.Cut(text, "\n")
	out, err := a.generateAs(ctx, tag, []message{{"system", planPrompt}, {"user", first}}, 100, planSchema)
	if err != nil {
		return nil, err
	}
	var got struct{ Kind, Title string }
	if err := json.Unmarshal([]byte(out), &got); err != nil || (got.Kind != "event" && got.Kind != "task") {
		return nil, nil
	}
	p := &plan{Kind: got.Kind, Title: called(got.Title, first, today), Book: "personal"}
	p.Date, p.Start, p.End, _ = when(text, today)
	// A task has a day but no time, so a reminder at a time goes in the calendar.
	if p.Start != "" && calendar {
		p.Kind = "event"
	} else if p.Start == "" && reminder.MatchString(text) {
		p.Kind = "task"
	}
	if p.Kind == "event" && !calendar {
		p.Kind = "task"
	}
	if p.Kind == "task" && !tasks {
		p.Kind = "event"
	}
	if companyCalendar.MatchString(text) {
		p.Book = "company"
	}
	return p, nil
}
