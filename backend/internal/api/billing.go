package api

// Billing for the client's admin: the invoices the vendor has issued to this
// installation's licence, and a button that opens the vendor's Stripe payment
// page for one of them. The platform never sees card details and never decides
// an amount; it asks the vendor's receiver, using the licence key.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"it-platform/backend/internal/audit"
)

type BillingItem struct {
	Description string `json:"description"`
	Qty         int    `json:"qty"`
	UnitCents   int64  `json:"unit_cents"`
}

type BillingInvoice struct {
	ID        int64         `json:"id"`
	Number    string        `json:"number"`
	Note      string        `json:"note"`
	Items     []BillingItem `json:"items"`
	Subtotal  int64         `json:"subtotal_cents"`
	Tax       int64         `json:"tax_cents"`
	Total     int64         `json:"total_cents"`
	Currency  string        `json:"currency"`
	Status    string        `json:"status"`
	IssuedAt  string        `json:"issued_at"`
	DueAt     string        `json:"due_at"`
	PaidAt    *string       `json:"paid_at"`
	Overdue   bool          `json:"overdue"`
	PayOnline bool          `json:"pay_online"`
}

type BillingList struct {
	Available bool             `json:"available"` // a licence and a vendor address exist
	Invoices  []BillingInvoice `json:"invoices"`
}

// vendorError is a refusal from the vendor, with the sentence it wants shown.
type vendorError struct {
	status int
	msg    string
}

func (e *vendorError) Error() string { return e.msg }

func (s *Server) billingAvailable(l licenceRow) bool { return s.accessAvailable(l) }

func (s *Server) billingCall(ctx context.Context, l licenceRow, method, path string, out any) error {
	return s.vendorCall(ctx, l, method, path, nil, out)
}

// vendorCall asks the vendor's receiver something, as this installation: the
// licence key and install id travel in headers, an optional body as JSON.
func (s *Server) vendorCall(ctx context.Context, l licenceRow, method, path string, body, out any) error {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(s.MonitorURL, "/")+path, rdr)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+l.Key)
	req.Header.Set("X-Install-Id", l.InstallID)
	resp, err := supportClient.Do(req)
	if err != nil {
		return &vendorError{http.StatusBadGateway, "Couldn't reach the support server. Check your internet connection and try again."}
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &e)
		switch resp.StatusCode {
		case http.StatusUnauthorized:
			return &vendorError{http.StatusBadGateway, "The support server did not recognise your licence key. Check it in About."}
		case http.StatusBadRequest:
			if e.Error != "" {
				return &vendorError{http.StatusBadRequest, e.Error}
			}
		case http.StatusForbidden:
			return &vendorError{http.StatusConflict, "Your licence is in use by another installation, so this one can't use it right now."}
		case http.StatusTooManyRequests:
			return &vendorError{http.StatusTooManyRequests, "You have sent a lot of messages in a short time. Try again in a few minutes."}
		case http.StatusServiceUnavailable, http.StatusNotFound, http.StatusConflict:
			if e.Error != "" {
				return &vendorError{resp.StatusCode, e.Error}
			}
		}
		return &vendorError{http.StatusBadGateway, fmt.Sprintf("The support server answered %d. Try again in a moment.", resp.StatusCode)}
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

func (s *Server) listInvoices(ctx context.Context, l licenceRow) (BillingList, error) {
	if !s.billingAvailable(l) {
		return BillingList{Invoices: []BillingInvoice{}}, nil
	}
	out := BillingList{Available: true, Invoices: []BillingInvoice{}}
	if err := s.billingCall(ctx, l, "GET", "/api/invoices", &out.Invoices); err != nil {
		return BillingList{}, err
	}
	return out, nil
}

// payInvoice returns the vendor's Stripe Checkout address for one invoice.
func (s *Server) payInvoice(ctx context.Context, l licenceRow, id int64) (string, error) {
	if !s.billingAvailable(l) {
		return "", &vendorError{http.StatusBadRequest, "Billing needs a licence key. Enter it in About first."}
	}
	var out struct {
		URL string `json:"url"`
	}
	if err := s.billingCall(ctx, l, "POST", "/api/invoices/"+url.PathEscape(strconv.FormatInt(id, 10))+"/pay", &out); err != nil {
		return "", err
	}
	// Only ever send the admin to a secure web address.
	if u, err := url.Parse(out.URL); err != nil || u.Scheme != "https" || u.Host == "" {
		return "", &vendorError{http.StatusBadGateway, "The billing server sent an unexpected answer."}
	}
	return out.URL, nil
}

func humaVendorError(err error) error {
	var v *vendorError
	if errors.As(err, &v) {
		return huma.NewError(v.status, v.msg)
	}
	return internalError("billing", err)
}

type BillingListOutput struct{ Body BillingList }

type PayInvoiceInput struct {
	SessionToken string `cookie:"itp_session"`
	ClientIP     string `header:"X-Real-IP"`
	ID           int64  `path:"id"`
}

type PayInvoiceOutput struct {
	Body struct {
		URL string `json:"url"`
	}
}

func registerBilling(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "billing-invoices", Method: "GET", Path: "/api/billing/invoices",
		Summary: "The invoices issued to this installation",
	}, func(ctx context.Context, in *AccessActionInput) (*BillingListOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		l, err := s.getLicence(ctx)
		if err != nil {
			return nil, internalError("read licence", err)
		}
		list, err := s.listInvoices(ctx, l)
		if err != nil {
			return nil, humaVendorError(err)
		}
		return &BillingListOutput{Body: list}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "billing-pay", Method: "POST", Path: "/api/billing/invoices/{id}/pay",
		Summary: "Open the payment page for an invoice",
	}, func(ctx context.Context, in *PayInvoiceInput) (*PayInvoiceOutput, error) {
		email, err := s.requireAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		l, err := s.getLicence(ctx)
		if err != nil {
			return nil, internalError("read licence", err)
		}
		link, err := s.payInvoice(ctx, l, in.ID)
		if err != nil {
			return nil, humaVendorError(err)
		}
		s.Audit.Record(audit.Entry{Actor: email, ActorKind: "admin", Action: "open-invoice-payment", Target: strconv.FormatInt(in.ID, 10), IP: in.ClientIP, Status: 200})
		out := &PayInvoiceOutput{}
		out.Body.URL = link
		return out, nil
	})
}
