package api

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"it-platform/backend/internal/access"
)

func (f *accessFixture) check(module string, headers map[string][]string) int {
	r := httptest.NewRequest("GET", "/api/internal/access?module="+module+"&by=basic", nil)
	for k, v := range headers {
		r.Header[k] = v
	}
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, r)
	return w.Code
}

// Each of these signs dana in on the calendar server, which reads the header
// far more loosely than Go does.
func TestLooseBasicHeadersDoNotSkipTheCheck(t *testing.T) {
	f := newAccessFixture(t)
	b64 := base64.StdEncoding.EncodeToString([]byte("dana:x"))
	utf16 := base64.StdEncoding.EncodeToString([]byte("d\x00a\x00n\x00a\x00:\x00x\x00"))
	utf7 := base64.StdEncoding.EncodeToString([]byte("+AGQ-ana:x"))
	for name, h := range map[string]map[string][]string{
		"two spaces":     {"Authorization": {"Basic  " + b64}},
		"junk in base64": {"Authorization": {"Basic " + b64[:4] + "!" + b64[4:]}},
		"no space":       {"Authorization": {"Basic" + b64}},
		"not base64":     {"Authorization": {"Basic !!!"}},
		"no colon":       {"Authorization": {"Basic " + base64.StdEncoding.EncodeToString([]byte("dana"))}},
		"lower case":     {"Authorization": {"basic " + b64}},
		"utf-16":         {"Authorization": {"Basic " + utf16}, "Content-Type": {"text/xml; charset=utf-16"}},
		"utf-7":          {"Authorization": {"Basic " + utf7}, "Content-Type": {"text/xml; charset=utf-7"}},
		"second charset": {"Authorization": {"Basic " + utf7}, "Content-Type": {"text/xml", "text/xml; charset=utf-7"}},
		"two sign-ins":   {"Authorization": {"Basic " + base64.StdEncoding.EncodeToString([]byte("sam:x")), "Basic " + b64}},
	} {
		if got := f.check("calendar-radicale", h); got != 403 {
			t.Errorf("%s: %d", name, got)
		}
	}
}

func TestOrdinaryClientsStillPass(t *testing.T) {
	f := newAccessFixture(t)
	sam := "Basic " + base64.StdEncoding.EncodeToString([]byte("sam:pässword:with colon"))
	for name, c := range map[string]struct {
		module string
		h      map[string][]string
	}{
		"utf-8":                  {"calendar-radicale", map[string][]string{"Authorization": {sam}, "Content-Type": {`application/xml; charset="UTF-8"`}}},
		"no header":              {"calendar-radicale", nil},
		"another scheme":         {"calendar-radicale", map[string][]string{"Authorization": {"Bearer t"}}},
		"any file type on drive": {"fileshare-webdav", map[string][]string{"Authorization": {sam}, "Content-Type": {"text/plain; charset=windows-1252"}}},
	} {
		if got := f.check(c.module, c.h); got != 204 {
			t.Errorf("%s: %d", name, got)
		}
	}
}

func TestUnreadableHeaderPassesWhenNothingIsUnticked(t *testing.T) {
	f := newAccessFixture(t)
	if err := f.s.Access.Replace(t.Context(), access.Modules, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.check("calendar-radicale", map[string][]string{"Authorization": {"Basic !!!"}}); got != 204 {
		t.Fatal(got)
	}
}

// Go's own cookie reader gives up beyond 3000 cookies; the module handlers'
// reader does not.
func TestPaddedCookiesDoNotSkipTheCheck(t *testing.T) {
	f := newAccessFixture(t)
	cookie := strings.Repeat("a;", 3001) + "itp_employee_session=" + f.token["dana"]
	for _, url := range []string{"/api/internal/access?module=chat&by=session", "/api/portal/calendar/events", "/api/portal/files"} {
		r := httptest.NewRequest("GET", url, nil)
		r.Header.Set("Cookie", cookie)
		w := httptest.NewRecorder()
		func() {
			defer func() { recover() }() // past the check, the handler has no modules in this test
			f.router.ServeHTTP(w, r)
		}()
		if w.Code != http.StatusForbidden {
			t.Errorf("%s: %d", url, w.Code)
		}
	}
}
