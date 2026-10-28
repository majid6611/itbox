package api

import (
	"reflect"
	"testing"
)

func TestDiffAttendees(t *testing.T) {
	added, kept, removed := diffAttendees("alice", []string{"bob", "carol", "alice"}, []string{"bob", "dan", "alice", "dan"})
	if !reflect.DeepEqual(added, []string{"dan"}) || !reflect.DeepEqual(kept, []string{"bob"}) || !reflect.DeepEqual(removed, []string{"carol"}) {
		t.Errorf("added=%v kept=%v removed=%v", added, kept, removed)
	}
	added, kept, removed = diffAttendees("alice", nil, []string{"alice"})
	if len(added)+len(kept)+len(removed) != 0 {
		t.Error("the organizer is never their own guest")
	}
}
