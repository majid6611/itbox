package app

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Reading a date and a time out of a sentence. A small model gets "next
// Friday" wrong, so this is ordinary code; what it misses is left empty on the
// card for the person to fill in. English only. When a sentence names several,
// the last wins: "tomorrow" … "no, make it Friday".

const monthName = `(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)(?:uary|ruary|ch|il|e|y|ust|t|tember|ober|ember)?\.?`

var (
	isoDate  = regexp.MustCompile(`\b(20\d\d)-(\d{1,2})-(\d{1,2})\b`)
	monthDay = regexp.MustCompile(`(?i)\b` + monthName + ` (\d{1,2})(?:st|nd|rd|th)?\b(?:,? (20\d\d))?`)
	dayMonth = regexp.MustCompile(`(?i)\b(\d{1,2})(?:st|nd|rd|th)?(?: of)? ` + monthName + `(?:,? (20\d\d))?(?:\b|\s|$)`)
	nearDay  = regexp.MustCompile(`(?i)\b(day after tomorrow|today|tonight|tomorrow|next week)\b`)
	inSpan   = regexp.MustCompile(`(?i)\bin (\d{1,3}|a|one|two|three|four|five|six) (day|week|month)s?\b`)
	weekday  = regexp.MustCompile(`(?i)\b(?:(?:next|this|on) )?(sunday|monday|tuesday|wednesday|thursday|friday|saturday)\b`)

	half      = `(a\.?m\.?|p\.?m\.?)`
	timeRange = regexp.MustCompile(`(?i)(?:\bfrom )?\b(\d{1,2})(?::([0-5]\d))? ?` + half + `? ?(?:-|–|to|until|till) ?(\d{1,2})(?::([0-5]\d))? ?` + half + `?(?:\b|\s|$)`)
	clockHalf = regexp.MustCompile(`(?i)(?:\bat )?\b(\d{1,2})(?:[:.]([0-5]\d))? ?` + half + `(?:\b|\s|$)`)
	clock24   = regexp.MustCompile(`(?i)(?:\bat )?\b([01]?\d|2[0-3]):([0-5]\d)\b`)
	atHour    = regexp.MustCompile(`(?i)\bat (\d{1,2})(?: o'clock)?(?:\s|$|[,!?]|\.(?:\s|$))`)
	noon      = regexp.MustCompile(`(?i)(?:\bat )?\bnoon\b`)
	lasting   = regexp.MustCompile(`(?i)\bfor (\d{1,3}|an?|one|two|three|half an) (hour|minute|min)s?\b`)
)

var numberWords = map[string]int{"a": 1, "an": 1, "one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6}

func number(s string) int {
	if n, ok := numberWords[strings.ToLower(s)]; ok {
		return n
	}
	n, _ := strconv.Atoi(s)
	return n
}

type found struct {
	from, to int
	value    time.Time
}

// last is the match that ends latest, and of those the longest.
func last(all []found) (best found, ok bool) {
	for _, f := range all {
		if !ok || f.to > best.to || (f.to == best.to && f.from < best.from) {
			best, ok = f, true
		}
	}
	return best, ok
}

func matches(re *regexp.Regexp, s string, value func(g []string) (time.Time, bool)) (out []found) {
	for _, m := range re.FindAllStringSubmatchIndex(s, -1) {
		g := make([]string, len(m)/2)
		for i := range g {
			if m[2*i] >= 0 {
				g[i] = s[m[2*i]:m[2*i+1]]
			}
		}
		if v, ok := value(g); ok {
			out = append(out, found{m[0], m[1], v})
		}
	}
	return out
}

func dates(s string, today time.Time) []found {
	day := func(year, month, d int) (time.Time, bool) {
		given := year != 0
		if !given {
			year = today.Year()
		}
		t := time.Date(year, time.Month(month), d, 0, 0, 0, 0, time.UTC)
		if t.Day() != d || int(t.Month()) != month {
			return t, false
		}
		if !given && t.Before(today) {
			t = t.AddDate(1, 0, 0)
		}
		return t, true
	}
	month := func(name string) int {
		return strings.Index("janfebmaraprmayjunjulaugsepoctnovdec", strings.ToLower(name))/3 + 1
	}
	all := matches(isoDate, s, func(g []string) (time.Time, bool) { return day(number(g[1]), number(g[2]), number(g[3])) })
	all = append(all, matches(monthDay, s, func(g []string) (time.Time, bool) { return day(number(g[3]), month(g[1]), number(g[2])) })...)
	all = append(all, matches(dayMonth, s, func(g []string) (time.Time, bool) { return day(number(g[3]), month(g[2]), number(g[1])) })...)
	all = append(all, matches(nearDay, s, func(g []string) (time.Time, bool) {
		ahead := map[string]int{"today": 0, "tonight": 0, "tomorrow": 1, "day after tomorrow": 2, "next week": 7}
		return today.AddDate(0, 0, ahead[strings.ToLower(g[1])]), true
	})...)
	all = append(all, matches(inSpan, s, func(g []string) (time.Time, bool) {
		n := number(g[1])
		switch strings.ToLower(g[2]) {
		case "week":
			return today.AddDate(0, 0, 7*n), true
		case "month":
			return today.AddDate(0, n, 0), true
		}
		return today.AddDate(0, 0, n), true
	})...)
	return append(all, matches(weekday, s, func(g []string) (time.Time, bool) {
		for i := 1; i <= 7; i++ {
			if t := today.AddDate(0, 0, i); strings.EqualFold(t.Weekday().String(), g[1]) {
				return t, true
			}
		}
		return today, false
	})...)
}

// clock turns "3", "30", "pm" into a time of day. With no am or pm, one to
// seven is taken as the afternoon.
func clock(hour, minute, half string) (time.Time, bool) {
	h, m := number(hour), number(minute)
	switch pm := strings.HasPrefix(strings.ToLower(half), "p"); {
	case half != "" && (h < 1 || h > 12):
		return time.Time{}, false
	case half != "":
		h %= 12
		if pm {
			h += 12
		}
	case h >= 1 && h <= 7 && !strings.HasPrefix(hour, "0"):
		h += 12
	}
	return time.Date(0, 1, 1, h, m, 0, 0, time.UTC), h < 24
}

// without blanks the matches out, so a date's digits aren't read as a time.
func without(s string, all []found) string {
	b := []byte(s)
	for _, f := range all {
		for i := f.from; i < f.to; i++ {
			b[i] = ' '
		}
	}
	return string(b)
}

func times(s string) (all []found, ends map[int]time.Time) {
	ends = map[int]time.Time{}
	for _, g := range timeRange.FindAllStringSubmatchIndex(s, -1) {
		part := func(i int) string {
			if g[2*i] < 0 {
				return ""
			}
			return s[g[2*i]:g[2*i+1]]
		}
		// "2 to 3" alone could be anything.
		sure := part(3) != "" || part(6) != "" || (part(2) != "" && part(5) != "") || strings.HasPrefix(strings.ToLower(s[g[0]:g[1]]), "from ")
		startHalf := part(3)
		if startHalf == "" && part(6) != "" && number(part(1))%12 <= number(part(4))%12 {
			startHalf = part(6) // "2 to 3pm" is all afternoon; "11 to 1pm" is not
		}
		start, ok := clock(part(1), part(2), startHalf)
		end, ok2 := clock(part(4), part(5), part(6))
		if sure && ok && ok2 {
			all = append(all, found{g[0], g[1], start})
			ends[g[1]] = end
		}
	}
	all = append(all, matches(clockHalf, s, func(g []string) (time.Time, bool) { return clock(g[1], g[2], g[3]) })...)
	all = append(all, matches(clock24, s, func(g []string) (time.Time, bool) { return clock(g[1], g[2], "") })...)
	all = append(all, matches(atHour, s, func(g []string) (time.Time, bool) { return clock(g[1], "", "") })...)
	all = append(all, matches(noon, s, func([]string) (time.Time, bool) { return clock("12", "", "") })...)
	return all, ends
}

// when returns the date ("2026-12-30") and the start and end ("15:00") named
// in s, each empty if not said, and s with those words taken out.
func when(s string, today time.Time) (date, start, end, rest string) {
	days := dates(s, today)
	if d, ok := last(days); ok {
		date = d.value.Format(time.DateOnly)
	}
	noDates := without(s, days)
	clocks, ends := times(noDates)
	rest = without(noDates, clocks)
	length := time.Hour
	if m := lasting.FindAllStringSubmatch(rest, -1); m != nil {
		g := m[len(m)-1]
		n := time.Duration(number(g[1]))
		switch {
		case strings.EqualFold(g[1], "half an"):
			length = 30 * time.Minute
		case strings.EqualFold(g[2], "hour"):
			length = n * time.Hour
		default:
			length = n * time.Minute
		}
		rest = lasting.ReplaceAllString(rest, " ")
	}
	// A range wins over the single times found inside it.
	t, ok := last(clocks)
	if !ok {
		return date, "", "", rest
	}
	until, ranged := ends[t.to]
	for _, c := range clocks {
		if e, is := ends[c.to]; is && c.from <= t.from && c.to >= t.to {
			t, until, ranged = c, e, true
		}
	}
	if !ranged || !until.After(t.value) {
		until = t.value.Add(length)
	}
	if until.Day() != t.value.Day() {
		until = time.Date(0, 1, 1, 23, 59, 0, 0, time.UTC)
	}
	return date, t.value.Format("15:04"), until.Format("15:04"), rest
}
