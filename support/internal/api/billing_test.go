package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const hookSecret = "whsec_test_secret"

// fakeStripe stands in for api.stripe.com.
type fakeStripe struct {
	mu   sync.Mutex
	form url.Values
	user string
	fail bool
	n    int
}

func (f *fakeStripe) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r.ParseForm()
	f.form = r.PostForm
	f.user, _, _ = r.BasicAuth()
	if r.URL.Path != "/v1/checkout/sessions" {
		w.WriteHeader(404)
		return
	}
	if f.fail {
		w.WriteHeader(400)
		w.Write([]byte(`{"error":{"message":"No such price"}}`))
		return
	}
	f.n++
	w.Write([]byte(`{"id":"cs_test_` + strconv.Itoa(f.n) + `","url":"https://checkout.stripe.test/c/pay/cs_test_` + strconv.Itoa(f.n) + `"}`))
}

type billingEnv struct {
	*env
	stripe *fakeStripe
	key    string
	lid    int64
	cookie func() string
	sent   chan string
}

func newBilling(t *testing.T, configured bool) *billingEnv {
	e := newEnv(t)
	b := &billingEnv{env: e, stripe: &fakeStripe{}, sent: make(chan string, 5)}
	if configured {
		ts := httptest.NewServer(b.stripe)
		t.Cleanup(ts.Close)
		e.srv.stripeKey, e.srv.stripeHook, e.srv.stripeBase = "sk_test_123", hookSecret, ts.URL
	}
	e.srv.send = func(_ context.Context, text string) error { b.sent <- text; return nil }
	b.key = e.newKey("Acme Dental")
	b.lid = 1
	return b
}

func (b *billingEnv) admin(method, path, body string) *httptest.ResponseRecorder {
	return b.do(method, path, body, adminHdr, b.login())
}

func (b *billingEnv) invoice(cents int, taxPct float64) map[string]any {
	b.t.Helper()
	body := `{"licence_id":1,"note":"December","items":[{"description":"Support plan","qty":1,"unit_cents":` + strconv.Itoa(cents) + `}],"tax_percent":` + strconv.FormatFloat(taxPct, 'f', -1, 64) + `}`
	w := b.admin("POST", "/admin/api/invoices", body)
	if w.Code != 200 {
		b.t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

func (b *billingEnv) clientList() []map[string]any {
	w := b.do("GET", "/api/invoices", "", map[string]string{"Authorization": "Bearer " + b.key})
	var out []map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

func (b *billingEnv) webhook(body string, ts time.Time, secret string) *httptest.ResponseRecorder {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(ts.Unix(), 10) + "." + body))
	sig := "t=" + strconv.FormatInt(ts.Unix(), 10) + ",v1=" + hex.EncodeToString(mac.Sum(nil))
	return b.do("POST", "/api/stripe/webhook", body, map[string]string{"Stripe-Signature": sig})
}

func paidEvent(id string, session string, invoice int, amount int, cur, status string) string {
	return `{"id":"` + id + `","type":"checkout.session.completed","data":{"object":{"id":"` + session + `","payment_status":"` + status +
		`","amount_total":` + strconv.Itoa(amount) + `,"currency":"` + cur + `","payment_intent":"pi_` + session + `","metadata":{"invoice_id":"` + strconv.Itoa(invoice) + `"}}}}`
}

func TestAdminCreatesAndClientSeesInvoice(t *testing.T) {
	b := newBilling(t, true)
	inv := b.invoice(10000, 5)
	if inv["number"] != "INV-2026-0001" || inv["total_cents"].(float64) != 10500 || inv["status"] != "open" {
		t.Errorf("%v", inv)
	}
	list := b.clientList()
	if len(list) != 1 || list[0]["total_cents"].(float64) != 10500 || list[0]["pay_online"] != true || list[0]["customer"] != nil && list[0]["customer"] != "" {
		t.Errorf("client view: %v", list)
	}
	// default tax and due date when the form leaves them out
	w := b.admin("POST", "/admin/api/invoices", `{"licence_id":1,"items":[{"description":"x","qty":2,"unit_cents":1000}]}`)
	var d map[string]any
	json.Unmarshal(w.Body.Bytes(), &d)
	if d["tax_cents"].(float64) != 100 || d["due_at"] != "2026-12-29" {
		t.Errorf("defaults: %v", d)
	}
}

func TestClientsOnlySeeTheirOwnInvoices(t *testing.T) {
	b := newBilling(t, true)
	other := b.newKey("Birch Law")
	b.invoice(5000, 5)
	hdr := map[string]string{"Authorization": "Bearer " + other}
	var l []any
	json.Unmarshal(b.do("GET", "/api/invoices", "", hdr).Body.Bytes(), &l)
	if len(l) != 0 {
		t.Errorf("leaked: %v", l)
	}
	if w := b.do("POST", "/api/invoices/1/pay", "", hdr); w.Code != 404 {
		t.Errorf("paying another licence's invoice: %d", w.Code)
	}
	if w := b.do("GET", "/api/invoices", "", nil); w.Code != 401 {
		t.Errorf("no key: %d", w.Code)
	}
}

func TestBadInvoiceFormsAreRefused(t *testing.T) {
	b := newBilling(t, true)
	for _, body := range []string{
		`{"licence_id":1,"items":[]}`,
		`{"licence_id":1,"items":[{"description":"x","qty":1,"unit_cents":-1}]}`,
		`{"licence_id":1,"items":[{"description":"x","qty":1,"unit_cents":100}],"tax_percent":99}`,
		`{"licence_id":1,"items":[{"description":"","qty":1,"unit_cents":100}]}`,
		`not json`,
	} {
		if w := b.admin("POST", "/admin/api/invoices", body); w.Code != 400 {
			t.Errorf("%s: %d", body, w.Code)
		}
	}
	if w := b.admin("POST", "/admin/api/invoices", `{"licence_id":42,"items":[{"description":"x","qty":1,"unit_cents":100}]}`); w.Code != 404 {
		t.Errorf("unknown licence: %d", w.Code)
	}
	for _, r := range [][2]string{{"GET", "/admin/api/invoices"}, {"GET", "/admin/api/payments"}, {"GET", "/admin/api/billing"}, {"POST", "/admin/api/invoices/1/void"}, {"POST", "/admin/api/invoices/1/paid"}} {
		if w := b.do(r[0], r[1], `{}`, adminHdr); w.Code != 401 {
			t.Errorf("%v without a session: %d", r, w.Code)
		}
	}
}

func TestPayOpensCheckoutForTheInvoiceTotal(t *testing.T) {
	b := newBilling(t, true)
	b.invoice(10000, 5)
	w := b.do("POST", "/api/invoices/1/pay", "", map[string]string{"Authorization": "Bearer " + b.key})
	if w.Code != 200 || !strings.HasPrefix(w.Body.String(), `{"url":"https://checkout.stripe.test/`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	f := b.stripe.form
	if b.stripe.user != "sk_test_123" || f.Get("line_items[0][price_data][unit_amount]") != "10500" || f.Get("line_items[0][price_data][currency]") != "cad" ||
		f.Get("mode") != "payment" || f.Get("metadata[invoice_id]") != "1" || !strings.HasSuffix(f.Get("success_url"), "/paid") || f.Get("line_items[0][quantity]") != "1" {
		t.Errorf("stripe was asked: %v as %q", f, b.stripe.user)
	}
}

func TestPayRefusals(t *testing.T) {
	hdr := func(b *billingEnv) map[string]string { return map[string]string{"Authorization": "Bearer " + b.key} }
	b := newBilling(t, false)
	b.invoice(1000, 0)
	if w := b.do("POST", "/api/invoices/1/pay", "", hdr(b)); w.Code != 503 || !strings.Contains(w.Body.String(), "support@yycit.net") {
		t.Errorf("not configured: %d %s", w.Code, w.Body)
	}
	if l := b.clientList(); l[0]["pay_online"] != false {
		t.Error("offers online payment that is not set up")
	}
	b = newBilling(t, true)
	b.invoice(1000, 0)
	b.stripe.fail = true
	if w := b.do("POST", "/api/invoices/1/pay", "", hdr(b)); w.Code != 502 || strings.Contains(w.Body.String(), "No such price") {
		t.Errorf("stripe failure: %d %s", w.Code, w.Body)
	}
	b.stripe.fail = false
	b.admin("POST", "/admin/api/invoices/1/void", "")
	if w := b.do("POST", "/api/invoices/1/pay", "", hdr(b)); w.Code != 409 {
		t.Errorf("void invoice: %d", w.Code)
	}
}

func TestWebhookPaysTheInvoiceOnce(t *testing.T) {
	b := newBilling(t, true)
	b.invoice(10000, 5)
	ev := paidEvent("evt_1", "cs_1", 1, 10500, "cad", "paid")
	if w := b.webhook(ev, b.now, hookSecret); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if l := b.clientList(); l[0]["status"] != "paid" || l[0]["paid_at"] == nil {
		t.Errorf("not paid: %v", l[0])
	}
	select {
	case msg := <-b.sent:
		if !strings.Contains(msg, "Acme Dental") || !strings.Contains(msg, "CAD 105.00") || !strings.Contains(msg, "INV-2026-0001") {
			t.Errorf("alert: %s", msg)
		}
	case <-time.After(2 * time.Second):
		t.Error("no payment alert")
	}
	// Stripe repeats events, and a second event names the same session
	b.webhook(ev, b.now, hookSecret)
	b.webhook(strings.Replace(ev, "evt_1", "evt_2", 1), b.now, hookSecret)
	var pays []map[string]any
	json.Unmarshal(b.admin("GET", "/admin/api/payments", "").Body.Bytes(), &pays)
	if len(pays) != 1 || pays[0]["method"] != "stripe" || pays[0]["reference"] != "pi_cs_1" || pays[0]["amount_cents"].(float64) != 10500 || pays[0]["customer"] != "Acme Dental" {
		t.Errorf("payments: %v", pays)
	}
}

func TestWebhookRejectsForgeries(t *testing.T) {
	b := newBilling(t, true)
	b.invoice(1000, 0)
	ev := paidEvent("evt_1", "cs_1", 1, 1000, "cad", "paid")
	for name, w := range map[string]*httptest.ResponseRecorder{
		"wrong secret": b.webhook(ev, b.now, "whsec_other"),
		"old":          b.webhook(ev, b.now.Add(-10*time.Minute), hookSecret),
		"future":       b.webhook(ev, b.now.Add(10*time.Minute), hookSecret),
		"unsigned":     b.do("POST", "/api/stripe/webhook", ev, nil),
		"garbled":      b.do("POST", "/api/stripe/webhook", ev, map[string]string{"Stripe-Signature": "t=abc,v1=zz"}),
	} {
		if w.Code != 400 {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	// a tampered body with a valid-looking signature for the original
	mac := hmac.New(sha256.New, []byte(hookSecret))
	mac.Write([]byte(strconv.FormatInt(b.now.Unix(), 10) + "." + ev))
	sig := "t=" + strconv.FormatInt(b.now.Unix(), 10) + ",v1=" + hex.EncodeToString(mac.Sum(nil))
	if w := b.do("POST", "/api/stripe/webhook", strings.Replace(ev, "1000", "1", 1), map[string]string{"Stripe-Signature": sig}); w.Code != 400 {
		t.Errorf("tampered body: %d", w.Code)
	}
	if l := b.clientList(); l[0]["status"] != "open" {
		t.Error("a forged event paid the invoice")
	}
	// without a configured secret nothing is believed
	b2 := newBilling(t, false)
	if w := b2.webhook(ev, b2.now, ""); w.Code != 400 {
		t.Errorf("no secret configured: %d", w.Code)
	}
}

func TestWebhookWithTheWrongAmountLeavesTheInvoiceOpen(t *testing.T) {
	b := newBilling(t, true)
	b.invoice(10000, 0)
	for i, ev := range []string{paidEvent("e1", "cs_a", 1, 100, "cad", "paid"), paidEvent("e2", "cs_b", 1, 10000, "usd", "paid")} {
		if w := b.webhook(ev, b.now, hookSecret); w.Code != 200 {
			t.Fatalf("%d: %d", i, w.Code)
		}
	}
	if l := b.clientList(); l[0]["status"] != "open" {
		t.Errorf("a payment of the wrong amount settled the invoice: %v", l[0]["status"])
	}
	var pays []map[string]any
	json.Unmarshal(b.admin("GET", "/admin/api/payments", "").Body.Bytes(), &pays)
	if len(pays) != 2 || !strings.Contains(pays[0]["note"].(string), "did not match") {
		t.Errorf("the money must still be on record: %v", pays)
	}
	select {
	case msg := <-b.sent:
		if !strings.Contains(msg, "CHECK A PAYMENT") {
			t.Errorf("alert: %s", msg)
		}
	case <-time.After(2 * time.Second):
		t.Error("no alert for a mismatched payment")
	}
}

func TestWebhookIgnoresWhatIsNotAPayment(t *testing.T) {
	b := newBilling(t, true)
	b.invoice(1000, 0)
	for _, ev := range []string{
		paidEvent("e1", "cs_1", 1, 1000, "cad", "unpaid"),
		paidEvent("e2", "cs_2", 99, 1000, "cad", "paid"), // not our invoice
		`{"id":"e3","type":"charge.refunded","data":{"object":{}}}`,
	} {
		if w := b.webhook(ev, b.now, hookSecret); w.Code != 200 {
			t.Errorf("%s: %d", ev[:30], w.Code)
		}
	}
	if l := b.clientList(); l[0]["status"] != "open" {
		t.Error("something that was not a payment settled the invoice")
	}
	var pays []any
	json.Unmarshal(b.admin("GET", "/admin/api/payments", "").Body.Bytes(), &pays)
	if len(pays) != 0 {
		t.Errorf("payments: %v", pays)
	}
}

func TestSupportCanVoidAndRecordAManualPayment(t *testing.T) {
	b := newBilling(t, true)
	b.invoice(1000, 0)
	b.invoice(2000, 0)
	if w := b.admin("POST", "/admin/api/invoices/1/void", ""); w.Code != 200 {
		t.Fatalf("void: %d", w.Code)
	}
	if w := b.admin("POST", "/admin/api/invoices/1/void", ""); w.Code != 409 {
		t.Errorf("void twice: %d", w.Code)
	}
	if w := b.admin("POST", "/admin/api/invoices/2/paid", `{"note":"e-transfer Dec 20"}`); w.Code != 200 {
		t.Fatalf("paid: %d %s", w.Code, w.Body)
	}
	if w := b.admin("POST", "/admin/api/invoices/2/paid", `{}`); w.Code != 409 {
		t.Errorf("paid twice: %d", w.Code)
	}
	if w := b.admin("POST", "/admin/api/invoices/1/paid", `{}`); w.Code != 409 {
		t.Errorf("paying a void invoice: %d", w.Code)
	}
	var pays []map[string]any
	json.Unmarshal(b.admin("GET", "/admin/api/payments", "").Body.Bytes(), &pays)
	if len(pays) != 1 || pays[0]["method"] != "manual" || pays[0]["reference"] != "e-transfer Dec 20" || pays[0]["amount_cents"].(float64) != 2000 {
		t.Errorf("%v", pays)
	}
}

func TestBillingSummary(t *testing.T) {
	b := newBilling(t, true)
	b.invoice(10000, 0)
	b.invoice(5000, 0)
	b.admin("POST", "/admin/api/invoices/2/paid", `{}`)
	b.now = b.now.Add(20 * 24 * time.Hour) // the first is now past its 14 days
	var s map[string]any
	json.Unmarshal(b.admin("GET", "/admin/api/billing", "").Body.Bytes(), &s)
	if s["outstanding_cents"].(float64) != 10000 || s["overdue_count"].(float64) != 1 || s["paid_30d_cents"].(float64) != 5000 ||
		s["stripe_configured"] != true || s["currency"] != "cad" || s["tax_percent"].(float64) != 5 {
		t.Errorf("%v", s)
	}
}

func TestPaidPagesNeedNoSignIn(t *testing.T) {
	b := newBilling(t, true)
	for path, want := range map[string]string{"/paid": "Payment received", "/pay-cancelled": "cancelled"} {
		w := b.do("GET", path, "", nil)
		body, _ := io.ReadAll(w.Body)
		if w.Code != 200 || !strings.Contains(string(body), want) {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
}
