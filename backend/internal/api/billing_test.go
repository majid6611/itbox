package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func billingVendor(t *testing.T, handler http.HandlerFunc) (*Server, licenceRow) {
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)
	return &Server{MonitorURL: ts.URL + "/"}, licenceRow{InstallID: "inst-1", Key: "KEY"}
}

func TestInvoicesAreFetchedWithTheLicenceKey(t *testing.T) {
	var gotAuth, gotPath string
	s, l := billingVendor(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotPath = r.Header.Get("Authorization"), r.URL.Path
		w.Write([]byte(`[{"id":4,"number":"INV-2026-0004","total_cents":10500,"currency":"cad","status":"open","due_at":"2026-12-30","overdue":false,"pay_online":true,"items":[{"description":"Plan","qty":1,"unit_cents":10000}]}]`))
	})
	got, err := s.listInvoices(context.Background(), l)
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer KEY" || gotPath != "/api/invoices" {
		t.Errorf("asked %s as %q", gotPath, gotAuth)
	}
	if !got.Available || len(got.Invoices) != 1 || got.Invoices[0].Number != "INV-2026-0004" || got.Invoices[0].Total != 10500 || !got.Invoices[0].PayOnline {
		t.Errorf("%+v", got)
	}
}

func TestNoLicenceMeansNoBillingAndNoCall(t *testing.T) {
	called := false
	s, _ := billingVendor(t, func(http.ResponseWriter, *http.Request) { called = true })
	got, err := s.listInvoices(context.Background(), licenceRow{})
	if err != nil || got.Available || len(got.Invoices) != 0 || got.Invoices == nil {
		t.Errorf("%+v %v", got, err)
	}
	if _, err := s.payInvoice(context.Background(), licenceRow{}, 1); err == nil {
		t.Error("paying without a licence")
	}
	if called {
		t.Error("asked the vendor without a licence")
	}
}

func TestPayReturnsTheVendorsSecurePage(t *testing.T) {
	var gotPath, gotMethod string
	s, l := billingVendor(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotMethod = r.URL.Path, r.Method
		w.Write([]byte(`{"url":"https://checkout.stripe.com/c/pay/cs_1"}`))
	})
	u, err := s.payInvoice(context.Background(), l, 4)
	if err != nil || u != "https://checkout.stripe.com/c/pay/cs_1" || gotPath != "/api/invoices/4/pay" || gotMethod != "POST" {
		t.Errorf("%q %v %s %s", u, err, gotMethod, gotPath)
	}
}

func TestPayRefusesAnythingButAnHTTPSAddress(t *testing.T) {
	for _, bad := range []string{`{"url":"http://evil.test/x"}`, `{"url":"javascript:alert(1)"}`, `{"url":""}`, `{}`, `not json`} {
		s, l := billingVendor(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(bad)) })
		if u, err := s.payInvoice(context.Background(), l, 1); err == nil {
			t.Errorf("%s accepted as %q", bad, u)
		}
	}
}

func TestVendorRefusalsAreExplainedInPlainWords(t *testing.T) {
	cases := []struct {
		code int
		body string
		want string
		keep bool // the vendor's own sentence is shown
	}{
		{503, `{"error":"Online payment is not set up yet. Please contact support@yycit.net to pay."}`, "not set up yet", true},
		{404, `{"error":"no such invoice"}`, "no such invoice", true},
		{409, `{"error":"this invoice is paid"}`, "invoice is paid", true},
		{401, `{"error":"licence key not recognised"}`, "did not recognise your licence", false},
		{500, `{"error":"database exploded"}`, "answered 500", false},
	}
	for _, c := range cases {
		s, l := billingVendor(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(c.code); w.Write([]byte(c.body)) })
		_, err := s.payInvoice(context.Background(), l, 1)
		var v *vendorError
		if !errors.As(err, &v) || !strings.Contains(v.msg, c.want) || strings.Contains(v.msg, "exploded") {
			t.Errorf("%d: %v", c.code, err)
		}
	}
}

func TestUnreachableVendorIsAFriendlyError(t *testing.T) {
	s := &Server{MonitorURL: "http://127.0.0.1:1"}
	_, err := s.listInvoices(context.Background(), licenceRow{Key: "K", InstallID: "i"})
	var v *vendorError
	if !errors.As(err, &v) || v.status != http.StatusBadGateway || strings.Contains(v.msg, "127.0.0.1") {
		t.Errorf("%v", err)
	}
	b, _ := json.Marshal(BillingList{Invoices: []BillingInvoice{}})
	if string(b) != `{"available":false,"invoices":[]}` {
		t.Errorf("empty list must encode as [], got %s", b)
	}
}
