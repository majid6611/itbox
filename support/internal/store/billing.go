package store

// Invoices and payments. Money is whole cents in one currency per invoice.
// An invoice is paid only by a payment the receiver has verified (Stripe's
// signed webhook) or that support recorded by hand; amounts always come from
// here, never from a client.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const billingSchema = `
CREATE TABLE IF NOT EXISTS invoices (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	number TEXT NOT NULL UNIQUE,
	licence_id INTEGER NOT NULL REFERENCES licences(id),
	note TEXT NOT NULL DEFAULT '',
	items TEXT NOT NULL,
	subtotal_cents INTEGER NOT NULL,
	tax_cents INTEGER NOT NULL,
	total_cents INTEGER NOT NULL,
	currency TEXT NOT NULL,
	status TEXT NOT NULL DEFAULT 'open',
	issued_at TEXT NOT NULL,
	due_at TEXT NOT NULL,
	paid_at TEXT,
	voided_at TEXT,
	stripe_session_id TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS invoices_licence ON invoices (licence_id, id DESC);
CREATE TABLE IF NOT EXISTS payments (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	invoice_id INTEGER NOT NULL REFERENCES invoices(id),
	licence_id INTEGER NOT NULL REFERENCES licences(id),
	amount_cents INTEGER NOT NULL,
	currency TEXT NOT NULL,
	method TEXT NOT NULL,
	reference TEXT NOT NULL DEFAULT '',
	event_id TEXT,
	note TEXT NOT NULL DEFAULT '',
	paid_at TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS payments_event ON payments (event_id) WHERE event_id IS NOT NULL;`

const (
	MaxItems      = 20
	MaxUnitCents  = 10_000_000    // 100,000.00
	MaxTotalCents = 1_000_000_000 // 10,000,000.00
)

var (
	ErrBadInvoice  = errors.New("invalid invoice")
	ErrInvoiceOpen = errors.New("only an open invoice can be changed")
)

type Item struct {
	Description string `json:"description"`
	Qty         int    `json:"qty"`
	UnitCents   int64  `json:"unit_cents"`
}

type Invoice struct {
	ID         int64   `json:"id"`
	Number     string  `json:"number"`
	LicenceID  int64   `json:"licence_id"`
	Customer   string  `json:"customer,omitempty"`
	Note       string  `json:"note"`
	Items      []Item  `json:"items"`
	Subtotal   int64   `json:"subtotal_cents"`
	Tax        int64   `json:"tax_cents"`
	Total      int64   `json:"total_cents"`
	Currency   string  `json:"currency"`
	Status     string  `json:"status"` // open | paid | void
	IssuedAt   string  `json:"issued_at"`
	DueAt      string  `json:"due_at"`
	PaidAt     *string `json:"paid_at"`
	VoidedAt   *string `json:"voided_at"`
	StripeSess string  `json:"-"`
	itemsJSON  string
}

// Overdue reports whether an open invoice is past its due date.
func (i Invoice) Overdue(now time.Time) bool {
	if i.Status != "open" {
		return false
	}
	d, err := time.Parse("2006-01-02", i.DueAt)
	return err == nil && now.UTC().Format("2006-01-02") > d.Format("2006-01-02")
}

// NewInvoice is what support types in.
type NewInvoice struct {
	LicenceID int64
	Note      string
	Items     []Item
	TaxBP     int // tax in basis points: 500 = 5%
	Currency  string
	DueDays   int
}

func validCurrency(c string) bool {
	if len(c) != 3 {
		return false
	}
	for _, r := range c {
		if r < 'a' || r > 'z' {
			return false
		}
	}
	return true
}

// Totals is the one place amounts are worked out: whole cents, tax rounded
// to the nearest cent.
func Totals(items []Item, taxBP int) (subtotal, tax, total int64, err error) {
	if len(items) == 0 || len(items) > MaxItems || taxBP < 0 || taxBP > 5000 {
		return 0, 0, 0, ErrBadInvoice
	}
	for _, it := range items {
		if strings.TrimSpace(it.Description) == "" || len(it.Description) > 200 || it.Qty < 1 || it.Qty > 10000 || it.UnitCents < 1 || it.UnitCents > MaxUnitCents {
			return 0, 0, 0, ErrBadInvoice
		}
		subtotal += int64(it.Qty) * it.UnitCents
	}
	tax = (subtotal*int64(taxBP) + 5000) / 10000
	total = subtotal + tax
	if total > MaxTotalCents {
		return 0, 0, 0, ErrBadInvoice
	}
	return subtotal, tax, total, nil
}

// CreateInvoice issues an invoice, numbered INV-<year>-<nnnn> in order.
func (s *Store) CreateInvoice(n NewInvoice, now time.Time) (Invoice, error) {
	cur := strings.ToLower(n.Currency)
	if !validCurrency(cur) || len(n.Note) > 500 || n.DueDays < 0 || n.DueDays > 365 {
		return Invoice{}, ErrBadInvoice
	}
	for i := range n.Items {
		n.Items[i].Description = strings.TrimSpace(n.Items[i].Description)
	}
	sub, tax, total, err := Totals(n.Items, n.TaxBP)
	if err != nil {
		return Invoice{}, err
	}
	raw, _ := json.Marshal(n.Items)
	tx, err := s.db.Begin()
	if err != nil {
		return Invoice{}, err
	}
	defer tx.Rollback()
	var ok int
	if err := tx.QueryRow(`SELECT count(*) FROM licences WHERE id = ?`, n.LicenceID).Scan(&ok); err != nil || ok == 0 {
		return Invoice{}, ErrNotFound
	}
	year := now.UTC().Format("2006")
	var count int
	if err := tx.QueryRow(`SELECT count(*) FROM invoices WHERE number LIKE ?`, "INV-"+year+"-%").Scan(&count); err != nil {
		return Invoice{}, err
	}
	number := fmt.Sprintf("INV-%s-%04d", year, count+1)
	issued := now.UTC().Format(TimeFmt)
	due := now.UTC().AddDate(0, 0, n.DueDays).Format("2006-01-02")
	res, err := tx.Exec(`INSERT INTO invoices (number, licence_id, note, items, subtotal_cents, tax_cents, total_cents, currency, issued_at, due_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, number, n.LicenceID, n.Note, string(raw), sub, tax, total, cur, issued, due)
	if err != nil {
		return Invoice{}, err
	}
	id, _ := res.LastInsertId()
	if err := tx.Commit(); err != nil {
		return Invoice{}, err
	}
	return s.Invoice(id)
}

const invoiceCols = `i.id, i.number, i.licence_id, (SELECT customer FROM licences WHERE id = i.licence_id), i.note, i.items,
	i.subtotal_cents, i.tax_cents, i.total_cents, i.currency, i.status, i.issued_at, i.due_at, i.paid_at, i.voided_at, i.stripe_session_id`

func scanInvoice(sc interface{ Scan(...any) error }) (Invoice, error) {
	var i Invoice
	var items string
	err := sc.Scan(&i.ID, &i.Number, &i.LicenceID, &i.Customer, &i.Note, &items, &i.Subtotal, &i.Tax, &i.Total, &i.Currency,
		&i.Status, &i.IssuedAt, &i.DueAt, &i.PaidAt, &i.VoidedAt, &i.StripeSess)
	if err != nil {
		return i, err
	}
	if err := json.Unmarshal([]byte(items), &i.Items); err != nil {
		i.Items = []Item{}
	}
	return i, nil
}

func (s *Store) Invoice(id int64) (Invoice, error) {
	i, err := scanInvoice(s.db.QueryRow(`SELECT `+invoiceCols+` FROM invoices i WHERE i.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Invoice{}, ErrNotFound
	}
	return i, err
}

// InvoiceFor is Invoice, but only if it belongs to the licence.
func (s *Store) InvoiceFor(licenceID, id int64) (Invoice, error) {
	i, err := s.Invoice(id)
	if err != nil {
		return Invoice{}, err
	}
	if i.LicenceID != licenceID {
		return Invoice{}, ErrNotFound // never reveal that it exists
	}
	return i, nil
}

// Invoices lists newest first. licenceID 0 means every licence.
func (s *Store) Invoices(licenceID int64, limit int) ([]Invoice, error) {
	q := `SELECT ` + invoiceCols + ` FROM invoices i`
	args := []any{}
	if licenceID != 0 {
		q += ` WHERE i.licence_id = ?`
		args = append(args, licenceID)
	}
	q += ` ORDER BY i.id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Invoice{}
	for rows.Next() {
		i, err := scanInvoice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (s *Store) SetStripeSession(id int64, session string) error {
	_, err := s.db.Exec(`UPDATE invoices SET stripe_session_id = ? WHERE id = ? AND status = 'open'`, session, id)
	return err
}

// VoidInvoice cancels an open invoice.
func (s *Store) VoidInvoice(id int64, now time.Time) error {
	res, err := s.db.Exec(`UPDATE invoices SET status = 'void', voided_at = ? WHERE id = ? AND status = 'open'`, now.UTC().Format(TimeFmt), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.Invoice(id); err != nil {
			return err
		}
		return ErrInvoiceOpen
	}
	return nil
}

// Payment is money received against an invoice.
type Payment struct {
	ID        int64  `json:"id"`
	InvoiceID int64  `json:"invoice_id"`
	Number    string `json:"number"`
	LicenceID int64  `json:"licence_id"`
	Customer  string `json:"customer"`
	Amount    int64  `json:"amount_cents"`
	Currency  string `json:"currency"`
	Method    string `json:"method"` // stripe | manual
	Reference string `json:"reference"`
	Note      string `json:"note"`
	PaidAt    string `json:"paid_at"`
	EventID   string `json:"-"`
}

// RecordPayment stores a payment and, when settle is true and the invoice is
// still open, marks it paid, in one step. A payment with an event id already
// seen is ignored (Stripe repeats webhooks); it returns false for those.
// Money is never dropped: a payment on a void or already-paid invoice is still
// recorded, with a note, and the invoice is left alone.
func (s *Store) RecordPayment(p Payment, settle bool, now time.Time) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if p.EventID != "" {
		var seen int
		if err := tx.QueryRow(`SELECT count(*) FROM payments WHERE event_id = ?`, p.EventID).Scan(&seen); err != nil {
			return false, err
		}
		if seen > 0 {
			return false, nil
		}
	}
	var licence int64
	var status string
	if err := tx.QueryRow(`SELECT licence_id, status FROM invoices WHERE id = ?`, p.InvoiceID).Scan(&licence, &status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, ErrNotFound
		}
		return false, err
	}
	note := p.Note
	if settle && status != "open" {
		settle = false
		note = strings.TrimSpace(note + " (invoice was already " + status + ")")
	}
	at := now.UTC().Format(TimeFmt)
	var ev any
	if p.EventID != "" {
		ev = p.EventID
	}
	if _, err := tx.Exec(`INSERT INTO payments (invoice_id, licence_id, amount_cents, currency, method, reference, event_id, note, paid_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, p.InvoiceID, licence, p.Amount, strings.ToLower(p.Currency), p.Method, p.Reference, ev, note, at); err != nil {
		return false, err
	}
	if settle {
		if _, err := tx.Exec(`UPDATE invoices SET status = 'paid', paid_at = ? WHERE id = ?`, at, p.InvoiceID); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

// Payments lists everything received, newest first.
func (s *Store) Payments(limit int) ([]Payment, error) {
	rows, err := s.db.Query(`SELECT p.id, p.invoice_id, i.number, p.licence_id, (SELECT customer FROM licences WHERE id = p.licence_id),
		p.amount_cents, p.currency, p.method, p.reference, p.note, p.paid_at
		FROM payments p JOIN invoices i ON i.id = p.invoice_id ORDER BY p.id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Payment{}
	for rows.Next() {
		var p Payment
		if err := rows.Scan(&p.ID, &p.InvoiceID, &p.Number, &p.LicenceID, &p.Customer, &p.Amount, &p.Currency, &p.Method, &p.Reference, &p.Note, &p.PaidAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
