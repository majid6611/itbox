package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLatestRelease(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`[{"name":"desktop-v9.0.0"},{"name":"v1.9.0"},{"name":"v1.10.0"},{"name":"v2.0.0-rc1"},{"name":"v1.2.3"}]`))
	}))
	defer srv.Close()
	got, err := latestRelease(t.Context(), srv.URL)
	if err != nil || got != "1.10.0" {
		t.Errorf("latest = %q %v", got, err)
	}
	if !newerVersion("1.10.0", "1.9.9") || newerVersion("1.3.1", "1.3.1") || newerVersion("1.0.0", "1.3.1") {
		t.Error("version order")
	}
}

func TestAnUpdateWhoseHelperIsGoneHasFailed(t *testing.T) {
	s := &Server{SnapshotDir: t.TempDir()}
	s.writeUpdate(updateFile{State: "running", Target: "9.0.0"})
	if got := s.updateProgress(t.Context()); got.State != "failed" {
		t.Errorf("state = %q", got.State)
	}
	s.startingUpdate.Store(true) // the helper is still being downloaded
	if got := s.updateProgress(t.Context()); got.State != "running" {
		t.Errorf("state = %q", got.State)
	}
}
