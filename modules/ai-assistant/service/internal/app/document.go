package app

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Reading a Word or PDF file and picking the parts that bear on a question. A
// small model on an ordinary processor reads slowly, so it can't be given a
// whole contract.

const (
	maxFileBytes   = 20 << 20
	maxTextBytes   = 4 << 20
	documentBudget = 5000 // characters of the file given to the model
	blockMax       = 900  // longer paragraphs are cut, so picking stays precise
	headingMax     = 80   // a shorter line is taken with what follows it
)

var (
	errNoText     = errors.New("no text in the file") // usually a scan
	errUnreadable = errors.New("the file can't be read")
	errKind       = errors.New("not a kind of file that can be read")
)

// block is one paragraph of a file. Page is 0 where the format has no pages.
type block struct {
	Page int    `json:"page,omitempty"`
	Text string `json:"text"`
}

func readable(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".pdf", ".docx", ".txt", ".md":
		return true
	}
	return false
}

// extract turns a file into paragraphs.
func extract(ctx context.Context, name string, data []byte) ([]block, error) {
	var pages []string
	var err error
	switch strings.ToLower(path.Ext(name)) {
	case ".pdf":
		pages, err = pdfPages(ctx, data)
	case ".docx":
		var text string
		text, err = docxText(data)
		pages = []string{text}
	case ".txt", ".md":
		pages = []string{strings.ToValidUTF8(string(data[:min(len(data), maxTextBytes)]), "")}
	default:
		return nil, errKind
	}
	if err != nil {
		return nil, err
	}
	blocks := blocksOf(pages, strings.EqualFold(path.Ext(name), ".pdf"))
	if len(blocks) == 0 {
		return nil, errNoText
	}
	return blocks, nil
}

// pdfPages runs pdftotext, which puts a form feed after each page. The file
// comes from a person, so the reader gets a time limit.
func pdfPages(ctx context.Context, data []byte) ([]string, error) {
	f, err := os.CreateTemp("", "doc-*.pdf")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "pdftotext", "-enc", "UTF-8", f.Name(), "-")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("pdftotext: %w", err)
	}
	text, readErr := io.ReadAll(io.LimitReader(out, maxTextBytes))
	if len(text) == maxTextBytes {
		cancel() // enough; don't wait for the rest
		cmd.Wait()
		return strings.Split(string(text), "\f"), nil
	}
	if err := cmd.Wait(); err != nil || readErr != nil {
		return nil, errUnreadable // damaged, or locked with a password
	}
	return strings.Split(string(text), "\f"), nil
}

// docxText reads the body of a Word file, one paragraph to a line with a blank
// line after it.
func docxText(data []byte) (string, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", errUnreadable
	}
	f, err := z.Open("word/document.xml")
	if err != nil {
		return "", errUnreadable
	}
	defer f.Close()
	// Limited, so a tiny file can't unpack into gigabytes.
	d := xml.NewDecoder(io.LimitReader(f, 32<<20))
	var b strings.Builder
	inText := false
	for b.Len() < maxTextBytes {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			if b.Len() > 0 {
				break
			}
			return "", errUnreadable
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "t":
				inText = true
			case "tab", "br":
				b.WriteByte(' ')
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inText = false
			case "p":
				b.WriteString("\n\n")
			}
		case xml.CharData:
			if inText {
				b.Write(t)
			}
		}
	}
	return b.String(), nil
}

// paragraphs splits pages at blank lines. A sentence that runs over a page
// break comes out of a PDF as two paragraphs; they are put back together, or
// the second half ("times in one month.") is left behind when picking.
func paragraphs(pages []string, numbered bool) []block {
	var out []block
	for n, page := range pages {
		number := 0
		if numbered {
			number = n + 1
		}
		for _, para := range strings.Split(strings.ReplaceAll(page, "\r", ""), "\n\n") {
			para = strings.Join(strings.Fields(para), " ")
			if para == "" {
				continue
			}
			if i := len(out) - 1; i >= 0 && unfinished(out[i].Text, para) {
				out[i].Text += " " + para
				continue
			}
			out = append(out, block{number, para})
		}
	}
	return out
}

// unfinished reports whether next carries on the sentence text stopped in.
func unfinished(text, next string) bool {
	first, _ := utf8.DecodeRuneInString(next)
	last, _ := utf8.DecodeLastRuneInString(text)
	return unicode.IsLower(first) && (unicode.IsLetter(last) || unicode.IsDigit(last) || last == ',')
}

// blocksOf makes the paragraphs the right size. A heading stays with its
// paragraph.
func blocksOf(pages []string, numbered bool) []block {
	var out []block
	heading, number := "", 0
	add := func(text string) {
		for text != "" {
			r := []rune(text)
			if len(r) <= blockMax {
				out = append(out, block{number, text})
				return
			}
			// Cut after a sentence, or else between words.
			cut := string(r[:blockMax])
			at := strings.LastIndex(cut, ". ")
			if at < len(cut)/2 {
				at = strings.LastIndex(cut, " ")
			}
			if at <= 0 {
				at = len(cut) - 1
			}
			out = append(out, block{number, strings.TrimSpace(cut[:at+1])})
			text = strings.TrimSpace(text[at+1:])
		}
	}
	for _, p := range paragraphs(pages, numbered) {
		if p.Page != number && heading != "" { // a heading alone at a page's end
			add(heading)
			heading = ""
		}
		number = p.Page
		switch para := p.Text; {
		case len([]rune(para)) < headingMax && !strings.HasSuffix(para, "."):
			heading = strings.TrimSpace(heading + " " + para)
			if len([]rune(heading)) >= headingMax*2 { // a list, not a heading
				add(heading)
				heading = ""
			}
		default:
			add(strings.TrimSpace(heading + " " + para))
			heading = ""
		}
	}
	if heading != "" {
		add(heading)
	}
	return out
}

var stopWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`a an and are am as at be been being but by can could did do does for from get got had has have he her him his how i if in into is it its may me might must my no not of off on or our out over she should so some than that the their them then there these they this those to too up us was we were what when where which who why will with would you your about any here just need want tell please file document say says`) {
		stopWords[w] = true
	}
}

// terms are the words of a question worth looking for, shortened so that
// "payments" also finds "payment".
func terms(question string) []string {
	words := strings.FieldsFunc(strings.ToLower(question), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r)
	})
	var out []string
	for _, w := range words {
		if len([]rune(w)) < 2 || stopWords[w] {
			continue
		}
		if len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") {
			w = strings.TrimSuffix(w, "s")
		}
		if !slices.Contains(out, w) && len(out) < 20 {
			out = append(out, w)
		}
	}
	return out
}

// pick returns what the model is given, best matches first, and whether parts
// of the file were left out. A word found in few paragraphs counts for more.
func pick(blocks []block, question string) ([]block, bool) {
	found := terms(question)
	low := make([]string, len(blocks))
	total := 0
	for i, b := range blocks {
		low[i] = strings.ToLower(b.Text)
		total += len([]rune(b.Text))
	}
	score := make([]float64, len(blocks))
	for _, t := range found {
		var in []int
		for i := range low {
			if strings.Contains(low[i], t) {
				in = append(in, i)
			}
		}
		for _, i := range in {
			score[i] += math.Log(1 + float64(len(blocks))/float64(len(in)))
		}
	}
	order := make([]int, len(blocks))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		switch {
		case score[a] > score[b]:
			return -1
		case score[a] < score[b]:
			return 1
		}
		return 0
	})
	// A short file goes whole. Otherwise: the matches, each with the paragraph
	// after it, then the file in order. Room is always kept for its opening,
	// where the parties and the date are and which matching words rarely find.
	want := order
	if total > documentBudget {
		want = nil
		for _, i := range order {
			if score[i] > 0 {
				want = append(want, i)
			}
		}
		for _, i := range slices.Clone(want) {
			if i+1 < len(blocks) {
				want = append(want, i+1)
			}
		}
		for i := range blocks {
			want = append(want, i)
		}
	}
	left := documentBudget
	taken := map[int]bool{}
	var out []block
	opening := total > documentBudget
	if opening {
		left -= len([]rune(blocks[0].Text))
		taken[0] = true
	}
	for _, i := range want {
		n := len([]rune(blocks[i].Text))
		if taken[i] {
			continue
		}
		if n > left {
			break
		}
		taken[i] = true
		left -= n
		out = append(out, blocks[i])
	}
	if opening { // last, so what matched is shown first
		out = append(out, blocks[0])
	}
	return out, len(out) < len(blocks)
}
