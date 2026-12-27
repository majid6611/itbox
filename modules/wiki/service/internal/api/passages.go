package api

import (
	"context"
	"html"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/danielgtaylor/huma/v2"
)

// Passages are the parts of wiki pages that bear on a question asked in plain
// words. The AI assistant asks for them with the person's own session, so the
// page permissions are decided here and nowhere else.

const (
	maxPassagePages = 3
	passageBudget   = 3500 // characters over all pages; a small model reads slowly
)

type Passage struct {
	Path  string `json:"path"`
	Title string `json:"title"`
	Text  string `json:"text"`
}

type PassagesInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	Q            string `query:"q" maxLength:"2000"`
}

type PassagesOutput struct {
	Body struct {
		Passages []Passage `json:"passages"`
	}
}

// Words that say nothing about which page is meant.
var stopWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`a an and are am as at be been being but by can could did do does for from get got had has have he her him his how i if in into is it its may me might must my no not of off on or our out over she should so some than that the their them then there these they this those to too up us was we were what when where which who why will with would you your about any there here just need want tell please`) {
		stopWords[w] = true
	}
}

// searchTerms are the words of a question worth looking for.
func searchTerms(q string) []string {
	words := strings.FieldsFunc(strings.ToLower(q), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r)
	})
	var out []string
	for _, w := range words {
		if len([]rune(w)) < 2 || stopWords[w] || slices.Contains(out, w) {
			continue
		}
		// "passwords" should find "password"; matching is by prefix.
		if len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") {
			w = strings.TrimSuffix(w, "s")
		}
		out = append(out, w)
		if len(out) == 20 {
			break
		}
	}
	return out
}

var (
	blockEnd = regexp.MustCompile(`(?i)</(p|h[1-6]|li|tr|div|blockquote|pre)>|<br\s*/?>`)
	anyTag   = regexp.MustCompile(`<[^>]*>`)
)

// paragraphs is a stored page as plain text, one block per entry.
func paragraphs(content string) []string {
	text := anyTag.ReplaceAllString(blockEnd.ReplaceAllString(content, "\n"), " ")
	var out []string
	for _, line := range strings.Split(html.UnescapeString(text), "\n") {
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// excerpt keeps the paragraphs that mention most of the terms, in the order
// they stand on the page, within budget characters.
func excerpt(paras []string, terms []string, budget int) string {
	all := strings.Join(paras, "\n")
	if len(all) <= budget {
		return all
	}
	score := make([]int, len(paras))
	order := make([]int, len(paras))
	for i, p := range paras {
		low := strings.ToLower(p)
		for _, t := range terms {
			if strings.Contains(low, t) {
				score[i]++
			}
		}
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return score[b] - score[a] })
	keep := make([]bool, len(paras))
	left := budget
	// A match often continues in the next paragraph, so that comes along.
	for _, i := range order {
		if score[i] == 0 {
			break
		}
		for _, j := range []int{i, i + 1} {
			if j < len(paras) && !keep[j] && len(paras[j])+1 <= left {
				keep[j] = true
				left -= len(paras[j]) + 1
			}
		}
	}
	var out []string
	for i, k := range keep {
		if k {
			out = append(out, paras[i])
		}
	}
	if len(out) == 0 { // only the title matched, or one huge paragraph
		r := []rune(all)
		return string(r[:min(len(r), budget)])
	}
	return strings.Join(out, "\n")
}

func (s *Server) passages(ctx context.Context, groups []string, question string) ([]Passage, error) {
	terms := searchTerms(question)
	if len(terms) == 0 {
		return []Passage{}, nil
	}
	rules, err := s.allRules(ctx)
	if err != nil {
		return nil, err
	}
	any := strings.Join(terms, ":* | ") + ":*"
	rows, err := s.DB.Query(ctx, `
		WITH cur AS (
			SELECT p.id, p.path, p.title, r.content,
			       setweight(to_tsvector('simple', regexp_replace(p.title, '[^[:alnum:]]+', ' ', 'g')), 'A') ||
			       setweight(to_tsvector('simple', regexp_replace(regexp_replace(r.content, '<[^>]+>', ' ', 'g'), '[^[:alnum:]]+', ' ', 'g')), 'B') AS words
			FROM wiki_pages p
			JOIN LATERAL (
				SELECT content FROM wiki_revisions WHERE page_id = p.id ORDER BY id DESC LIMIT 1
			) r ON true
		), q AS (SELECT to_tsquery('simple', $1) AS tsq)
		SELECT cur.id, cur.path, cur.title, cur.content
		FROM cur, q
		WHERE cur.words @@ q.tsq
		ORDER BY ts_rank(cur.words, q.tsq) DESC, cur.path
		LIMIT 100
	`, any)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Passage{}
	left := passageBudget
	for rows.Next() {
		var id int
		var path, title, content string
		if err := rows.Scan(&id, &path, &title, &content); err != nil {
			return nil, err
		}
		if !ruleAllows(rules[id], groups, false) {
			continue
		}
		// The best page may use most of the room; the others share the rest.
		share := left
		if len(out) == 0 {
			share = left * 2 / 3
		}
		text := excerpt(paragraphs(content), terms, share)
		if text == "" {
			continue
		}
		left -= len(text)
		out = append(out, Passage{Path: path, Title: title, Text: text})
		if len(out) == maxPassagePages || left < 300 {
			break
		}
	}
	return out, rows.Err()
}

func registerPassages(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "wiki-passages",
		Method:      "GET",
		Path:        "/api/portal/wiki/passages",
		Summary:     "Parts of readable pages that bear on a question",
	}, func(ctx context.Context, in *PassagesInput) (*PassagesOutput, error) {
		username, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		// Without the directory only pages open to everyone are used.
		groups, _ := s.employeeGroups(ctx, username)
		found, err := s.passages(ctx, groups, in.Q)
		if err != nil {
			return nil, internalError("passages", err)
		}
		out := &PassagesOutput{}
		out.Body.Passages = found
		return out, nil
	})
}
