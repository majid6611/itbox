// Package zone holds the office's time zone: the one chosen in Settings, or
// else the Linux machine's own. It covers what the server itself writes; a
// person's screen uses their browser's zone.
package zone

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"
)

var chosen atomic.Pointer[time.Location]

// Set chooses a zone by name ("Europe/Berlin"); "" goes back to the machine's.
func Set(name string) error {
	if name == "" {
		chosen.Store(nil)
		return nil
	}
	loc, err := time.LoadLocation(name)
	// "Local" loads, but names nothing a module could be given.
	if err != nil || name == "Local" || strings.TrimSpace(name) != name || strings.ContainsAny(name, "\r\n") {
		return fmt.Errorf("unknown time zone %q", name)
	}
	chosen.Store(loc)
	return nil
}

// Location is the zone to read and write clock times in.
func Location() *time.Location {
	if loc := chosen.Load(); loc != nil {
		return loc
	}
	return time.Local
}
