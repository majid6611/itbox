package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// SameSite=Lax cookies are sent from every "same site" page, which includes any
// other nip.io address when the platform is reached at its default one. Only the
// platform's own pages may make a browser change something.
func TestOtherOriginsCannotChangeAnything(t *testing.T) {
	router := NewRouter(&Server{})
	for name, c := range map[string]struct {
		headers map[string]string
		refused bool
	}{
		"another nip.io address": {map[string]string{"Origin": "http://203.0.113.7.nip.io"}, true},
		"another port":           {map[string]string{"Origin": "http://10.0.0.5.nip.io:8000"}, true},
		"same site over HTTPS":   {map[string]string{"Origin": "https://evil.company.com", "Sec-Fetch-Site": "same-site"}, true},
		"our own page":           {map[string]string{"Origin": "http://10.0.0.5.nip.io"}, false},
		"not a browser":          {nil, false},
	} {
		req := httptest.NewRequest("POST", "http://10.0.0.5.nip.io/api/no-such-route", nil)
		for k, v := range c.headers {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if refused := w.Code == http.StatusForbidden; refused != c.refused {
			t.Errorf("%s: got %d", name, w.Code)
		}
	}
}
