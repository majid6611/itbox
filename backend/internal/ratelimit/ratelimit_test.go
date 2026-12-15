package ratelimit

import (
	"testing"
	"time"
)

func TestIdleKeysExpireWithoutResettingActiveLimits(t *testing.T) {
	l := New(3, time.Minute)
	l.attempts["gone"] = []time.Time{time.Now().Add(-2 * time.Minute)}
	for i := 0; i < 100; i++ {
		l.RecordFailure("active")
	}
	l.nextSweep = time.Time{}
	if !l.Allowed("new") || l.Allowed("active") {
		t.Fatal("incorrect limit after sweep")
	}
	if len(l.attempts) != 1 || len(l.attempts["active"]) != 3 {
		t.Fatalf("retained keys: %v", l.attempts)
	}
	l.Reset("active")
	if !l.Allowed("active") || len(l.attempts) != 0 {
		t.Fatal("reset retained state")
	}
}
