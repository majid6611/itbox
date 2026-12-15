package webdavfs

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestEnsureFolderAfterRestart(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "MKCOL" || r.URL.Path != "/staff1/" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if calls.Add(1) == 1 {
			// Drop the first response while the file service restarts.
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(http.StatusMethodNotAllowed)
	}))
	defer server.Close()
	if err := NewClient(server.URL, "admin", "fixture").EnsureFolder(t.Context(), "staff1"); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatalf("requests: %d", calls.Load())
	}
}

func TestEnsureFolderStopsOnForbiddenOrCancellation(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	client := NewClient(server.URL, "admin", "fixture")
	if client.EnsureFolder(t.Context(), "staff1") == nil {
		t.Fatal("expected denial")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := client.EnsureFolder(ctx, "staff1"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("requests: %d", calls.Load())
	}
}
