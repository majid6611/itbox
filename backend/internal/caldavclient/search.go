package caldavclient

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-ical"
)

// Search returns the events in a calendar, at any date, whose title, notes or
// location contain query. A repeating event is returned once, at its next
// date (its last one when it is over); a date changed on its own is an event
// of its own.
func Search(ctx context.Context, baseURL, authUser, authPass, calendarPath, query string, now time.Time) ([]Event, error) {
	raw, err := ListRaw(ctx, baseURL, authUser, authPass, calendarPath)
	if err != nil {
		return nil, err
	}
	var out []Event
	for _, r := range raw {
		out = append(out, matches(r.Cal, query, now)...)
	}
	return out, nil
}

// matches is Search for one stored calendar entry.
func matches(cal *ical.Calendar, query string, now time.Time) []Event {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return nil
	}
	hit := func(c *ical.Component) bool {
		for _, name := range []string{ical.PropSummary, ical.PropDescription, ical.PropLocation} {
			if v, _ := c.Props.Text(name); strings.Contains(strings.ToLower(v), query) {
				return true
			}
		}
		return false
	}
	var out []Event
	var seriesHit bool
	for _, c := range cal.Children {
		if c.Name != ical.CompEvent || !hit(c) {
			continue
		}
		if c.Props.Get(ical.PropRecurrenceID) == nil {
			seriesHit = true
		} else if status, _ := c.Props.Text(ical.PropStatus); !strings.EqualFold(status, "CANCELLED") {
			out = append(out, readEvent(c))
		}
	}
	if seriesHit {
		if e, ok := seriesDate(cal, now); ok {
			out = append(out, e)
		}
	}
	SortForSearch(out, now, times)
	return out
}

// seriesDate is the one date to show for an event itself: the next one, else
// the latest one.
func seriesDate(cal *ical.Calendar, now time.Time) (Event, bool) {
	main := mainEvent(cal)
	if main == nil {
		return Event{}, false
	}
	own := readEvent(main)
	if own.Repeat == "" {
		return own, true
	}
	// Widen the window until a date turns up, so a daily event isn't
	// expanded over years.
	for _, years := range []int{1, 5, 30} {
		for _, e := range eventsIn(cal, now, now.AddDate(years, 0, 0)) {
			if !e.ChangedDate {
				return e, true
			}
		}
	}
	past := eventsIn(cal, own.Start.Add(-24*time.Hour), now)
	for i := len(past) - 1; i >= 0; i-- {
		if !past[i].ChangedDate {
			return past[i], true
		}
	}
	return Event{}, false
}

// SortForSearch puts what is still to come first, soonest first, then what is
// over, newest first.
func SortForSearch[E any](evs []E, now time.Time, when func(E) (start, end time.Time)) {
	slices.SortStableFunc(evs, func(a, b E) int {
		aStart, aEnd := when(a)
		bStart, bEnd := when(b)
		aOver, bOver := !aEnd.After(now), !bEnd.After(now)
		switch {
		case aOver && bOver:
			return bStart.Compare(aStart)
		case aOver:
			return 1
		case bOver:
			return -1
		}
		return aStart.Compare(bStart)
	})
}

func times(e Event) (time.Time, time.Time) { return e.Start, e.End }
