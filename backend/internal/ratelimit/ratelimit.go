// Package ratelimit provides a tiny in-memory, per-key sliding-window
// limiter — just enough to stop unlimited brute-force attempts against a
// login endpoint. Not meant for anything beyond that: single-instance,
// in-memory (a restart clears it), keyed by client IP.
package ratelimit

import (
	"sync"
	"time"
)

type Limiter struct {
	mu        sync.Mutex
	attempts  map[string][]time.Time
	max       int
	window    time.Duration
	nextSweep time.Time
}

// New returns a limiter allowing at most max failed attempts per key
// within window.
func New(max int, window time.Duration) *Limiter {
	return &Limiter{attempts: make(map[string][]time.Time), max: max, window: window}
}

// Allowed reports whether key is currently under its failure limit. Call
// this before attempting the real check (password compare, LDAP bind,
// ...) so a blocked caller can't even trigger that work.
func (l *Limiter) Allowed(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.prune(key, time.Now())) < l.max
}

// RecordFailure counts one failed attempt against key.
func (l *Limiter) RecordFailure(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	kept := l.prune(key, now)
	if len(kept) >= l.max && len(kept) > 0 {
		kept = kept[1:]
	}
	l.attempts[key] = append(kept, now)
}

// Reset clears key's failure count — call on a successful login so a
// legitimate user who mistyped their password a few times isn't left
// half-throttled.
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, key)
}

// prune must be called with l.mu held.
func (l *Limiter) prune(key string, now time.Time) []time.Time {
	cutoff := now.Add(-l.window)
	// Drop inactive keys even when that address never comes back. No
	// maintenance goroutine is needed while the platform is idle.
	if !now.Before(l.nextSweep) {
		for k, times := range l.attempts {
			if len(times) == 0 || !times[len(times)-1].After(cutoff) {
				delete(l.attempts, k)
			}
		}
		l.nextSweep = now.Add(l.window)
	}
	times := l.attempts[key]
	for len(times) > 0 && !times[0].After(cutoff) {
		times = times[1:]
	}
	if len(times) == 0 {
		delete(l.attempts, key)
	} else {
		l.attempts[key] = times
	}
	return times
}
