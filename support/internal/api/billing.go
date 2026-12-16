package api

// Invoices and Stripe payments.
//
//	box (licence key)  GET /api/invoices, POST /api/invoices/{id}/pay
//	Stripe             POST /api/stripe/webhook   (signed; the only way an online payment is believed)
//	support (password) /admin/api/invoices, /admin/api/payments, /admin/api/billing
//
// Amounts come from the invoice in the database. A client only chooses which
// of its own open invoices to pay; Stripe's signed webhook, checked against the
// invoice's amount and currency, is what marks it paid.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"it-platform/support/internal/store"
)

const (
	stripeTolerance = 5 * time.Minute
	maxWebhookBytes = 1 << 20
	listMax         = 500
)

// ---- Stripe ----

func (s *Server) stripeBaseURL() string {
	if s.stripeBase != "" {
		return s.stripeBase
	}
	return "https://api.stripe.com"
}

func (s *Server) stripeConfigured() bool { return s.stripeKey != "" }

// stripeCheckout opens a hosted Stripe Checkout page for the invoice's total.
func (s *Server) stripeCheckout(ctx context.Context, inv store.Invoice) (id, link string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	base := strings.TrimRight(s.publicURL, "/")
	f := url.Values{}
	f.Set("mode", "payment")
	f.Set("success_url", base+"/paid")
	f.Set("cancel_url", base+"/pay-cancelled")
	f.Set("client_reference_id", strconv.FormatInt(inv.ID, 10))
	f.Set("metadata[invoice_id]", strconv.FormatInt(inv.ID, 10))
	f.Set("metadata[invoice_number]", inv.Number)
	f.Set("payment_intent_data[description]", "ITBox invoice "+inv.Number)
	f.Set("payment_intent_data[metadata][invoice_id]", strconv.FormatInt(inv.ID, 10))
	f.Set("line_items[0][quantity]", "1")
	f.Set("line_items[0][price_data][currency]", inv.Currency)
	f.Set("line_items[0][price_data][unit_amount]", strconv.FormatInt(inv.Total, 10))
	f.Set("line_items[0][price_data][product_data][name]", "Invoice "+inv.Number)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.stripeBaseURL()+"/v1/checkout/sessions", strings.NewReader(f.Encode()))
	if err != nil {
		return "", "", err
	}
	req.SetBasicAuth(s.stripeKey, "")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out struct {
		ID    string `json:"id"`
		URL   string `json:"url"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &out)
	if resp.StatusCode/100 != 2 || out.ID == "" || out.URL == "" {
		return "", "", fmt.Errorf("stripe answered %d: %s", resp.StatusCode, out.Error.Message)
	}
	return out.ID, out.URL, nil
}

// verifyStripe checks the Stripe-Signature header: t=<unix>,v1=<hex hmac of
// "<t>.<body>">, within a few minutes of now.
func verifyStripe(header string, body []byte, secret string, now time.Time) bool {
	if secret == "" {
		return false
	}
	var ts string
	var sigs []string
	for _, part := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch k {
		case "t":
			ts = v
		case "v1":
			sigs = append(sigs, v)
		}
	}
	n, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || len(sigs) == 0 {
		return false
	}
	if d := now.Sub(time.Unix(n, 0)); d > stripeTolerance || d < -stripeTolerance {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "."))
	mac.Write(body)
	want := hex.EncodeToString(mac.Sum(nil))
	for _, sg := range sigs {
		if hmac.Equal([]byte(sg), []byte(want)) {
			return true
		}
	}
	return false
}

type stripeEvent struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Data struct {
		Object struct {
			ID            string            `json:"id"`
			PaymentStatus string            `json:"payment_status"`
			AmountTotal   int64             `json:"amount_total"`
			Currency      string            `json:"currency"`
			PaymentIntent string            `json:"payment_intent"`
			Metadata      map[string]string `json:"metadata"`
		} `json:"object"`
	} `json:"data"`
}

func (s *Server) stripeWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBytes))
	if err != nil {
		fail(w, http.StatusRequestEntityTooLarge, "too large")
		return
	}
	if !verifyStripe(r.Header.Get("Stripe-Signature"), body, s.stripeHook, s.now()) {
		fail(w, http.StatusBadRequest, "bad signature")
		return
	}
	var ev stripeEvent
	if err := json.Unmarshal(body, &ev); err != nil {
		fail(w, http.StatusBadRequest, "not an event")
		return
	}
	o := ev.Data.Object
	if (ev.Type != "checkout.session.completed" && ev.Type != "checkout.session.async_payment_succeeded") || o.PaymentStatus != "paid" {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true}) // not about money received: nothing to do
		return
	}
	id, _ := strconv.ParseInt(o.Metadata["invoice_id"], 10, 64)
	inv, err := s.st.Invoice(id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true}) // not one of ours
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "try again") // Stripe retries a non-2xx
		return
	}
	match := o.AmountTotal == inv.Total && strings.EqualFold(o.Currency, inv.Currency)
	p := store.Payment{InvoiceID: inv.ID, Amount: o.AmountTotal, Currency: o.Currency, Method: "stripe", Reference: o.PaymentIntent,
		EventID: o.ID} // one payment per checkout session, however many events mention it
	if !match {
		p.Note = "amount or currency did not match the invoice; invoice left open"
	}
	fresh, err := s.st.RecordPayment(p, match, s.now())
	if err != nil {
		fail(w, http.StatusInternalServerError, "try again")
		return
	}
	if fresh {
		s.notifyPayment(inv, p, match)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func money(cents int64, cur string) string {
	return fmt.Sprintf("%s %.2f", strings.ToUpper(cur), float64(cents)/100)
}

// notifyPayment tells the alert channel (if one is set) that money arrived.
func (s *Server) notifyPayment(inv store.Invoice, p store.Payment, settled bool) {
	if s.send == nil {
		return
	}
	text := fmt.Sprintf("Payment received: %s paid %s (%s)", inv.Customer, money(p.Amount, p.Currency), inv.Number)
	if !settled {
		text = fmt.Sprintf("CHECK A PAYMENT: %s sent %s for %s but it does not match the invoice (%s). The invoice is still open.", inv.Customer, money(p.Amount, p.Currency), inv.Number, money(inv.Total, inv.Currency))
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = s.send(ctx, text)
	}()
}

// ---- the client's side ----

type clientInvoice struct {
	store.Invoice
	Overdue   bool `json:"overdue"`
	PayOnline bool `json:"pay_online"`
}

func (s *Server) clientInvoices(w http.ResponseWriter, r *http.Request) {
	lid, ok := s.licenceID(w, r)
	if !ok {
		return
	}
	list, err := s.st.Invoices(lid, listMax)
	if err != nil {
		fail(w, http.StatusInternalServerError, "try again later")
		return
	}
	out := make([]clientInvoice, 0, len(list))
	for _, i := range list {
		i.Customer = "" // the client knows who it is
		out = append(out, clientInvoice{Invoice: i, Overdue: i.Overdue(s.now()), PayOnline: s.stripeConfigured() && i.Status == "open"})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) clientPay(w http.ResponseWriter, r *http.Request) {
	lid, ok := s.licenceID(w, r)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	inv, err := s.st.InvoiceFor(lid, id)
	if errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "no such invoice")
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "try again later")
		return
	}
	if inv.Status != "open" {
		fail(w, http.StatusConflict, "this invoice is "+inv.Status)
		return
	}
	if !s.stripeConfigured() {
		fail(w, http.StatusServiceUnavailable, "Online payment is not set up yet. Please contact support@yycit.net to pay.")
		return
	}
	sess, link, err := s.stripeCheckout(r.Context(), inv)
	if err != nil {
		fail(w, http.StatusBadGateway, "The payment page could not be opened. Try again in a moment.")
		return
	}
	_ = s.st.SetStripeSession(inv.ID, sess)
	writeJSON(w, http.StatusOK, map[string]string{"url": link})
}

// ---- support team ----

func (s *Server) adminInvoices(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.Invoices(0, listMax)
	if err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}
	out := make([]clientInvoice, 0, len(list))
	for _, i := range list {
		out = append(out, clientInvoice{Invoice: i, Overdue: i.Overdue(s.now())})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) adminCreateInvoice(w http.ResponseWriter, r *http.Request) {
	var in struct {
		LicenceID  int64        `json:"licence_id"`
		Note       string       `json:"note"`
		Items      []store.Item `json:"items"`
		TaxPercent *float64     `json:"tax_percent"`
		DueDays    *int         `json:"due_days"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "not a valid invoice")
		return
	}
	tax, due := s.taxBP, 14
	if in.TaxPercent != nil {
		tax = int(math.Round(*in.TaxPercent * 100))
	}
	if in.DueDays != nil {
		due = *in.DueDays
	}
	inv, err := s.st.CreateInvoice(store.NewInvoice{LicenceID: in.LicenceID, Note: strings.TrimSpace(in.Note), Items: in.Items, TaxBP: tax, Currency: s.currency, DueDays: due}, s.now())
	switch {
	case errors.Is(err, store.ErrBadInvoice):
		fail(w, http.StatusBadRequest, "Check the invoice: every line needs a description, a whole quantity and a price, and the tax must be between 0 and 50%.")
		return
	case errors.Is(err, store.ErrNotFound):
		fail(w, http.StatusNotFound, "no such licence")
		return
	case err != nil:
		fail(w, http.StatusInternalServerError, "database error")
		return
	}
	writeJSON(w, http.StatusOK, inv)
}

func (s *Server) adminVoidInvoice(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	switch err := s.st.VoidInvoice(id, s.now()); {
	case errors.Is(err, store.ErrNotFound):
		fail(w, http.StatusNotFound, "no such invoice")
	case errors.Is(err, store.ErrInvoiceOpen):
		fail(w, http.StatusConflict, "only an open invoice can be voided")
	case err != nil:
		fail(w, http.StatusInternalServerError, "database error")
	default:
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

// adminMarkPaid records a payment that arrived outside Stripe (e-transfer,
// cheque, cash) for the full amount.
func (s *Server) adminMarkPaid(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var in struct{ Note string }
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in)
	inv, err := s.st.Invoice(id)
	if errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "no such invoice")
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}
	if inv.Status != "open" {
		fail(w, http.StatusConflict, "this invoice is "+inv.Status)
		return
	}
	note := strings.TrimSpace(in.Note)
	if len(note) > 200 {
		note = note[:200]
	}
	p := store.Payment{InvoiceID: inv.ID, Amount: inv.Total, Currency: inv.Currency, Method: "manual", Reference: note}
	if _, err := s.st.RecordPayment(p, true, s.now()); err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) adminPayments(w http.ResponseWriter, r *http.Request) {
	p, err := s.st.Payments(listMax)
	if err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// adminBilling is the numbers at the top of the Billing tab.
func (s *Server) adminBilling(w http.ResponseWriter, r *http.Request) {
	inv, err := s.st.Invoices(0, 5000)
	if err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}
	pay, err := s.st.Payments(5000)
	if err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}
	var outstanding int64
	overdue := 0
	for _, i := range inv {
		if i.Status == "open" {
			outstanding += i.Total
			if i.Overdue(s.now()) {
				overdue++
			}
		}
	}
	var paid30 int64
	cut := s.now().AddDate(0, 0, -30).UTC().Format(store.TimeFmt)
	for _, p := range pay {
		if p.PaidAt >= cut {
			paid30 += p.Amount
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"stripe_configured": s.stripeConfigured(), "webhook_configured": s.stripeHook != "",
		"currency": s.currency, "tax_percent": float64(s.taxBP) / 100,
		"outstanding_cents": outstanding, "overdue_count": overdue, "paid_30d_cents": paid30,
	})
}

func (s *Server) paidPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	msg, title := "Thank you. Your payment was received. You can close this tab and go back to ITBox; the invoice shows as paid within a minute.", "Payment received"
	if r.URL.Path == "/pay-cancelled" {
		msg, title = "The payment was cancelled and you were not charged. You can try again from ITBox whenever you like.", "Payment cancelled"
	}
	fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>%s</title><body style="font-family:system-ui,sans-serif;max-width:32rem;margin:4rem auto;padding:0 1rem"><h1>%s</h1><p>%s</p></body>`, title, title, msg)
}
