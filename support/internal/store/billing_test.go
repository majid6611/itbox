package store

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func billingStore(t *testing.T) (*Store, int64) {
	st, err := Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	l, _, err := st.CreateLicence("Acme", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return st, l.ID
}

var t0 = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

func oneItem(cents int64) []Item {
	return []Item{{Description: "Support plan", Qty: 1, UnitCents: cents}}
}

func TestTotalsAreWholeCentsWithRoundedTax(t *testing.T) {
	sub, tax, total, err := Totals([]Item{{Description: "a", Qty: 2, UnitCents: 1000}, {Description: "b", Qty: 1, UnitCents: 333}}, 500)
	if err != nil || sub != 2333 || tax != 117 || total != 2450 { // 116.65 rounds to 117
		t.Errorf("got %d %d %d %v", sub, tax, total, err)
	}
	if _, tax, _, _ := Totals(oneItem(1000), 0); tax != 0 {
		t.Errorf("no tax: %d", tax)
	}
}

func TestBadInvoicesAreRefused(t *testing.T) {
	st, lid := billingStore(t)
	bad := []NewInvoice{
		{LicenceID: lid, Items: nil, Currency: "cad"},
		{LicenceID: lid, Items: []Item{{Description: " ", Qty: 1, UnitCents: 100}}, Currency: "cad"},
		{LicenceID: lid, Items: []Item{{Description: "x", Qty: 0, UnitCents: 100}}, Currency: "cad"},
		{LicenceID: lid, Items: []Item{{Description: "x", Qty: 1, UnitCents: 0}}, Currency: "cad"},
		{LicenceID: lid, Items: []Item{{Description: "x", Qty: 1, UnitCents: -5}}, Currency: "cad"},
		{LicenceID: lid, Items: []Item{{Description: "x", Qty: 1, UnitCents: MaxUnitCents + 1}}, Currency: "cad"},
		{LicenceID: lid, Items: oneItem(100), Currency: "dollars"},
		{LicenceID: lid, Items: oneItem(100), Currency: "cad", TaxBP: 6000},
		{LicenceID: lid, Items: oneItem(100), Currency: "cad", TaxBP: -1},
		{LicenceID: lid, Items: oneItem(100), Currency: "cad", DueDays: -1},
		{LicenceID: lid, Items: oneItem(100), Currency: "cad", Note: strings.Repeat("x", 501)},
	}
	for i, n := range bad {
		if _, err := st.CreateInvoice(n, t0); !errors.Is(err, ErrBadInvoice) {
			t.Errorf("case %d accepted: %v", i, err)
		}
	}
	if _, err := st.CreateInvoice(NewInvoice{LicenceID: 999, Items: oneItem(100), Currency: "cad"}, t0); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown licence: %v", err)
	}
}

func TestInvoiceNumbersRunInOrderPerYear(t *testing.T) {
	st, lid := billingStore(t)
	mk := func(at time.Time) string {
		i, err := st.CreateInvoice(NewInvoice{LicenceID: lid, Items: oneItem(1000), Currency: "CAD", TaxBP: 500, DueDays: 14}, at)
		if err != nil {
			t.Fatal(err)
		}
		return i.Number
	}
	if a, b := mk(t0), mk(t0); a != "INV-2026-0001" || b != "INV-2026-0002" {
		t.Errorf("%s %s", a, b)
	}
	if c := mk(time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC)); c != "INV-2027-0001" {
		t.Errorf("new year: %s", c)
	}
	i, _ := st.Invoice(1)
	if i.Total != 1050 || i.Currency != "cad" || i.DueAt != "2026-12-30" || i.Customer != "Acme" || i.Status != "open" {
		t.Errorf("%+v", i)
	}
}

func TestInvoiceBelongsToItsLicence(t *testing.T) {
	st, lid := billingStore(t)
	other, _, _ := st.CreateLicence("Birch", t0)
	i, _ := st.CreateInvoice(NewInvoice{LicenceID: lid, Items: oneItem(500), Currency: "cad"}, t0)
	if _, err := st.InvoiceFor(other.ID, i.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("another licence saw the invoice: %v", err)
	}
	if _, err := st.InvoiceFor(lid, i.ID); err != nil {
		t.Error(err)
	}
	if l, _ := st.Invoices(other.ID, 10); len(l) != 0 {
		t.Error("list leaked")
	}
}

func TestPaymentSettlesOnceAndNeverLosesMoney(t *testing.T) {
	st, lid := billingStore(t)
	i, _ := st.CreateInvoice(NewInvoice{LicenceID: lid, Items: oneItem(1000), Currency: "cad"}, t0)
	p := Payment{InvoiceID: i.ID, Amount: 1000, Currency: "CAD", Method: "stripe", Reference: "pi_1", EventID: "cs_1"}
	if fresh, err := st.RecordPayment(p, true, t0); !fresh || err != nil {
		t.Fatalf("first: %v %v", fresh, err)
	}
	if got, _ := st.Invoice(i.ID); got.Status != "paid" || got.PaidAt == nil {
		t.Errorf("not paid: %+v", got)
	}
	if fresh, _ := st.RecordPayment(p, true, t0); fresh {
		t.Error("a repeated webhook was recorded twice")
	}
	// someone pays a second time with another session: kept, noted, status untouched
	p2 := p
	p2.EventID = "cs_2"
	if fresh, _ := st.RecordPayment(p2, true, t0); !fresh {
		t.Error("a second real payment was dropped")
	}
	list, _ := st.Payments(10)
	if len(list) != 2 || !strings.Contains(list[0].Note, "already paid") || list[0].Customer != "Acme" || list[0].Number != i.Number {
		t.Errorf("%+v", list)
	}
	// money on a void invoice is still recorded
	v, _ := st.CreateInvoice(NewInvoice{LicenceID: lid, Items: oneItem(200), Currency: "cad"}, t0)
	st.VoidInvoice(v.ID, t0)
	if fresh, _ := st.RecordPayment(Payment{InvoiceID: v.ID, Amount: 200, Currency: "cad", Method: "stripe", EventID: "cs_3"}, true, t0); !fresh {
		t.Error("payment on a void invoice dropped")
	}
	if got, _ := st.Invoice(v.ID); got.Status != "void" {
		t.Errorf("void invoice changed: %s", got.Status)
	}
}

func TestVoidOnlyOpen(t *testing.T) {
	st, lid := billingStore(t)
	i, _ := st.CreateInvoice(NewInvoice{LicenceID: lid, Items: oneItem(100), Currency: "cad"}, t0)
	if err := st.VoidInvoice(i.ID, t0); err != nil {
		t.Fatal(err)
	}
	if err := st.VoidInvoice(i.ID, t0); !errors.Is(err, ErrInvoiceOpen) {
		t.Errorf("twice: %v", err)
	}
	if err := st.VoidInvoice(77, t0); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
	if _, err := st.RecordPayment(Payment{InvoiceID: 77, Amount: 1, Currency: "cad", Method: "manual"}, true, t0); !errors.Is(err, ErrNotFound) {
		t.Errorf("payment for nothing: %v", err)
	}
}

func TestOverdue(t *testing.T) {
	i := Invoice{Status: "open", DueAt: "2026-12-15"}
	if !i.Overdue(t0) {
		t.Error("yesterday's due date should be overdue")
	}
	i.DueAt = "2026-12-16"
	if i.Overdue(t0) {
		t.Error("due today is not overdue yet")
	}
	i.Status, i.DueAt = "paid", "2020-01-01"
	if i.Overdue(t0) {
		t.Error("paid is never overdue")
	}
}
