package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPanelURLMustBeReachableFromOtherComputers(t *testing.T) {
	for url, ok := range map[string]bool{
		"http://10.0.0.5": true, "https://itbox.company.com": true,
		"http://localhost:8000": false, "http://127.0.0.1": false, "http://[::1]": false, "": false, "://": false,
	} {
		if got := checkPanelURL(url) == nil; got != ok {
			t.Errorf("%q accepted = %v", url, got)
		}
	}
}

func TestJoinNeedsNoLoginButRefusesGarbage(t *testing.T) {
	router := NewRouter(&Server{})
	req := httptest.NewRequest("GET", "/api/join/script", nil)
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	if res.Code != http.StatusOK || !strings.HasPrefix(res.Body.String(), "#!/bin/sh") {
		t.Errorf("script: %d", res.Code)
	}
	req = httptest.NewRequest("POST", "/api/join", strings.NewReader("token="+strings.Repeat("x", 10000)))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res = httptest.NewRecorder()
	router.ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest {
		t.Errorf("oversized join: %d", res.Code)
	}
}
