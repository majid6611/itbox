package api

import "testing"

func TestChangedNoticesMergeAndClear(t *testing.T) {
	s := &Server{changedKick: make(chan struct{}, 1)}
	s.noteChanged("alice")
	s.noteChanged("alice")
	s.noteChanged("bob")
	got := s.takeChanged()
	if len(got) != 2 {
		t.Fatalf("want alice and bob once each, got %v", got)
	}
	if again := s.takeChanged(); len(again) != 0 {
		t.Fatalf("notices must be cleared once taken, got %v", again)
	}
	if len(s.changedKick) != 1 {
		t.Fatal("the worker should have been woken exactly once")
	}
}
