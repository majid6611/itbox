package api

import (
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

type opened struct {
	SessionID int64  `json:"session_id"`
	Code      string `json:"code"`
	ExpiresAt string `json:"expires_at"`
	PublicKey string `json:"public_key"`
	Tunnel    struct {
		User   string `json:"user"`
		Secret string `json:"secret"`
		Port   int    `json:"port"`
	} `json:"tunnel"`
}

func (e *env) box(method, path, key, install string) *httptest.ResponseRecorder {
	return e.do(method, path, "", map[string]string{"Authorization": "Bearer " + key, "X-Install-Id": install})
}

func (e *env) openAccess(key string) opened {
	e.t.Helper()
	w := e.box("POST", "/api/access/open", key, installID)
	if w.Code != 200 {
		e.t.Fatalf("open: %d %s", w.Code, w.Body)
	}
	var o opened
	json.Unmarshal(w.Body.Bytes(), &o)
	return o
}

var adminHdr = map[string]string{"X-Requested-With": "support"}

func (e *env) claim(_ any, code string) *httptest.ResponseRecorder {
	return e.do("POST", "/admin/api/access/claim", `{"code":"`+code+`"}`, adminHdr, e.login())
}

func TestAccessOpenNeedsKeyAndInstall(t *testing.T) {
	e := newEnv(t)
	if w := e.box("POST", "/api/access/open", "ITB-nope", installID); w.Code != 401 {
		t.Errorf("bad key: %d", w.Code)
	}
	key := e.newKey("Acme")
	if w := e.box("POST", "/api/access/open", key, ""); w.Code != 400 {
		t.Errorf("no install id: %d", w.Code)
	}
	o := e.openAccess(key)
	if len(o.Code) != 8 || o.Code[3] != '-' || o.Tunnel.Port != 20001 || o.Tunnel.User == "" || len(o.Tunnel.Secret) < 20 {
		t.Errorf("odd session: %+v", o)
	}
	if o.ExpiresAt != e.now.Add(accessTTL).Format("2006-01-02T15:04:05Z") {
		t.Errorf("expires %s", o.ExpiresAt)
	}
}

// The key handed to the box must be the pair of the key support gets, and in
// the format every OpenSSH reads (not PKCS#8, which Ubuntu's refuses).
func TestAccessKeysMatch(t *testing.T) {
	e := newEnv(t)
	o := e.openAccess(e.newKey("Acme"))
	w := e.claim(nil, o.Code)
	var c struct {
		PrivateKey string `json:"private_key"`
	}
	json.Unmarshal(w.Body.Bytes(), &c)
	const head, foot = "-----BEGIN OPENSSH PRIVATE KEY-----\n", "-----END OPENSSH PRIVATE KEY-----\n"
	if !strings.HasPrefix(c.PrivateKey, head) || !strings.HasSuffix(c.PrivateKey, foot) {
		t.Fatalf("not an OpenSSH key: %.60q", c.PrivateKey)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(c.PrivateKey, head), foot), "\n", ""))
	if err != nil || !strings.HasPrefix(string(raw), "openssh-key-v1\x00") {
		t.Fatalf("bad body: %v", err)
	}
	parts := strings.Fields(o.PublicKey)
	if len(parts) < 2 || parts[0] != "ssh-ed25519" {
		t.Fatalf("public key %q", o.PublicKey)
	}
	wire, _ := base64.StdEncoding.DecodeString(parts[1])
	pub := wire[len(wire)-32:]
	if strings.Count(string(raw), string(pub)) != 3 { // public blob, private section, and the end of the 64-byte secret key
		t.Error("public key does not belong to the private key")
	}
}

func TestAccessOpenIsRateLimitedAndReplaces(t *testing.T) {
	e := newEnv(t)
	key := e.newKey("Acme")
	first := e.openAccess(key)
	if w := e.box("POST", "/api/access/open", key, installID); w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Errorf("immediate second open: %d", w.Code)
	}
	e.now = e.now.Add(2 * time.Minute)
	second := e.openAccess(key)
	if second.SessionID == first.SessionID {
		t.Error("expected a new session")
	}
	if second.Tunnel.Port != first.Tunnel.Port {
		t.Errorf("the replaced session's port should be reused: %d vs %d", second.Tunnel.Port, first.Tunnel.Port)
	}
	if w := e.claim(nil, first.Code); w.Code != 404 {
		t.Errorf("the replaced session's code still works: %d", w.Code)
	}
	list := e.do("GET", "/admin/api/access", "", nil, e.login()).Body.String()
	if !strings.Contains(list, `"closed_by":"replaced"`) {
		t.Errorf("history should say replaced: %s", list)
	}
	if strings.Contains(list, "BEGIN") || strings.Contains(list, first.Tunnel.Secret) {
		t.Error("the list must not carry secrets")
	}
}

func TestAccessLimitPerDay(t *testing.T) {
	e := newEnv(t)
	key := e.newKey("Acme")
	for i := 0; i < maxAccessDay; i++ {
		e.openAccess(key)
		e.now = e.now.Add(2 * time.Minute)
	}
	if w := e.box("POST", "/api/access/open", key, installID); w.Code != 429 {
		t.Errorf("over the daily limit: %d", w.Code)
	}
}

func TestAccessExpiresAndWipesSecrets(t *testing.T) {
	e := newEnv(t)
	key := e.newKey("Acme")
	o := e.openAccess(key)
	e.do("GET", "/admin/api/access/"+"1", "", nil) // no cookie: refused, not a crash
	var st struct {
		Active  bool `json:"active"`
		Claimed bool `json:"claimed"`
	}
	json.Unmarshal(e.box("GET", "/api/access", key, installID).Body.Bytes(), &st)
	if !st.Active || st.Claimed {
		t.Errorf("state %+v", st)
	}
	e.now = e.now.Add(accessTTL + time.Second)
	st.Active = true
	json.Unmarshal(e.box("GET", "/api/access", key, installID).Body.Bytes(), &st)
	if st.Active {
		t.Error("still active after expiry")
	}
	if w := e.claim(nil, o.Code); w.Code != 404 {
		t.Errorf("claim after expiry: %d", w.Code)
	}
	if w := e.do("GET", "/relay/api/tunnels", "", map[string]string{"Authorization": "Bearer relaysecret"}); w.Code != 401 {
		t.Errorf("relay route should be off without a token: %d", w.Code)
	}
	e.srv.relayToken = "relaysecret"
	w := e.do("GET", "/relay/api/tunnels", "", map[string]string{"Authorization": "Bearer relaysecret"})
	if strings.TrimSpace(w.Body.String()) != "[]" {
		t.Errorf("expired session still listed for the relay: %s", w.Body)
	}
}

func TestAccessCodeIsSingleUseAndShortLived(t *testing.T) {
	e := newEnv(t)
	key := e.newKey("Acme")
	o := e.openAccess(key)
	if w := e.claim(nil, "AAA-AAAA"); w.Code != 404 {
		t.Errorf("wrong code: %d", w.Code)
	}
	sloppy := strings.ToLower(strings.ReplaceAll(o.Code, "-", " "))
	w := e.claim(nil, sloppy)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Acme") || !strings.Contains(w.Body.String(), "PRIVATE KEY") {
		t.Fatalf("claim: %d %s", w.Code, w.Body)
	}
	if w := e.claim(nil, o.Code); w.Code != 404 {
		t.Errorf("second use: %d", w.Code)
	}
	// The details stay available to support while the session lives.
	cookie := e.login()
	if w := e.do("GET", "/admin/api/access/"+strconvID(o.SessionID), "", nil, cookie); w.Code != 200 {
		t.Errorf("details after claim: %d", w.Code)
	}
	// An unclaimed code dies after 15 minutes though the session lives on.
	e.now = e.now.Add(3 * time.Minute)
	o2 := e.openAccess(key)
	e.now = e.now.Add(16 * time.Minute)
	if w := e.claim(nil, o2.Code); w.Code != 404 {
		t.Errorf("stale code: %d", w.Code)
	}
}

func strconvID(n int64) string { return strconv.FormatInt(n, 10) }

func TestAccessGuessingIsBraked(t *testing.T) {
	e := newEnv(t)
	o := e.openAccess(e.newKey("Acme"))
	for i := 0; i < 5; i++ {
		e.claim(nil, "AAA-AAAA")
	}
	if w := e.claim(nil, o.Code); w.Code != 429 {
		t.Errorf("right code during the brake: %d", w.Code)
	}
	e.now = e.now.Add(61 * time.Second)
	if w := e.claim(nil, o.Code); w.Code != 200 {
		t.Errorf("after the brake: %d %s", w.Code, w.Body)
	}
}

func TestAccessClientAndSupportCanClose(t *testing.T) {
	e := newEnv(t)
	key := e.newKey("Acme")
	e.srv.relayToken = "relaysecret"
	relay := map[string]string{"Authorization": "Bearer relaysecret"}
	o := e.openAccess(key)
	if w := e.do("GET", "/relay/api/tunnels", "", relay); !strings.Contains(w.Body.String(), o.Tunnel.User) || strings.Contains(w.Body.String(), "wrong") {
		t.Errorf("relay list: %s", w.Body)
	}
	if w := e.do("GET", "/relay/api/tunnels", "", map[string]string{"Authorization": "Bearer nope"}); w.Code != 401 {
		t.Errorf("wrong relay token: %d", w.Code)
	}
	if w := e.box("POST", "/api/access/close", key, installID); w.Code != 200 {
		t.Fatalf("close: %d", w.Code)
	}
	if w := e.box("POST", "/api/access/close", key, installID); w.Code != 200 {
		t.Errorf("closing twice should be fine: %d", w.Code)
	}
	if w := e.do("GET", "/relay/api/tunnels", "", relay); strings.TrimSpace(w.Body.String()) != "[]" {
		t.Errorf("closed session still listed: %s", w.Body)
	}
	e.now = e.now.Add(2 * time.Minute)
	o2 := e.openAccess(key)
	w := e.do("POST", "/admin/api/access/"+strconvID(o2.SessionID)+"/close", "", adminHdr, e.login())
	if w.Code != 200 {
		t.Fatalf("support close: %d %s", w.Code, w.Body)
	}
	list := e.do("GET", "/admin/api/access", "", nil, e.login()).Body.String()
	if !strings.Contains(list, `"closed_by":"client"`) || !strings.Contains(list, `"closed_by":"support"`) {
		t.Errorf("history should say who closed: %s", list)
	}
}

func TestAccessSecondInstallAndRevocation(t *testing.T) {
	e := newEnv(t)
	key := e.newKey("Acme")
	// install A reports, so it holds the licence
	e.do("POST", "/api/report", reportBody("[]"), map[string]string{"Authorization": "Bearer " + key})
	other := "99999999-2222-3333-4444-555555555555"
	if w := e.box("POST", "/api/access/open", key, other); w.Code != 403 {
		t.Errorf("a second live install opened a session: %d", w.Code)
	}
	o := e.openAccess(key)
	// revoking the licence ends the session
	c := e.login()
	e.do("POST", "/admin/api/licences/1/revoke", "", adminHdr, c)
	if w := e.claim(nil, o.Code); w.Code != 404 {
		t.Errorf("claim after revoke: %d", w.Code)
	}
	if w := e.box("GET", "/api/access", key, installID); w.Code != 401 {
		t.Errorf("revoked key: %d", w.Code)
	}
	list := e.do("GET", "/admin/api/access", "", nil, c).Body.String()
	if !strings.Contains(list, `"closed_by":"revoked"`) {
		t.Errorf("history: %s", list)
	}
}

func TestAccessAdminRoutesNeedSession(t *testing.T) {
	e := newEnv(t)
	for _, r := range [][2]string{{"GET", "/admin/api/access"}, {"POST", "/admin/api/access/claim"}, {"POST", "/admin/api/access/1/close"}, {"GET", "/admin/api/access/1"}} {
		if w := e.do(r[0], r[1], `{"code":"x"}`, adminHdr); w.Code != 401 {
			t.Errorf("%v without a session: %d", r, w.Code)
		}
	}
}
