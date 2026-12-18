package api

// Support tickets for the client's admin: write to the vendor from inside the
// platform and read the answers. Nothing is stored here — the tickets live on
// the vendor's receiver, which only ever shows an installation its own, and
// which refuses everything without a valid licence key. Without a licence the
// page says so and nothing is sent.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/danielgtaylor/huma/v2"

	"it-platform/backend/internal/audit"
)

type TicketMessageOut struct {
	ID     int64  `json:"id"`
	Author string `json:"author"` // "customer" or "support"
	Body   string `json:"body"`
	At     string `json:"at"`
}

type TicketOut struct {
	ID        int64              `json:"id"`
	Title     string             `json:"title"`
	Severity  string             `json:"severity"`
	Status    string             `json:"status"`
	CreatedAt string             `json:"created_at"`
	UpdatedAt string             `json:"updated_at"`
	ClosedAt  *string            `json:"closed_at"`
	WaitingOn string             `json:"waiting_on"`
	Messages  []TicketMessageOut `json:"messages"`
}

type TicketList struct {
	Available bool        `json:"available"` // a licence and a vendor address exist
	Tickets   []TicketOut `json:"tickets"`
}

type TicketListOutput struct{ Body TicketList }

type NewTicketInput struct {
	SessionToken string `cookie:"itp_session"`
	ClientIP     string `header:"X-Real-IP"`
	Body         struct {
		Title      string `json:"title" maxLength:"500"`
		Text       string `json:"body" maxLength:"20000"`
		Urgent     bool   `json:"urgent,omitempty"`
		AttachFile bool   `json:"attach_file,omitempty"`
	}
}

type NewTicketOutput struct {
	Body struct {
		ID int64 `json:"id"`
	}
}

type TicketReplyInput struct {
	SessionToken string `cookie:"itp_session"`
	ClientIP     string `header:"X-Real-IP"`
	ID           int64  `path:"id"`
	Body         struct {
		Text string `json:"body" maxLength:"20000"`
	}
}

func (s *Server) listTickets(ctx context.Context, l licenceRow) (TicketList, error) {
	if !s.accessAvailable(l) {
		return TicketList{Tickets: []TicketOut{}}, nil
	}
	out := TicketList{Available: true, Tickets: []TicketOut{}}
	if err := s.vendorCall(ctx, l, "GET", "/api/tickets", nil, &out.Tickets); err != nil {
		return TicketList{}, err
	}
	return out, nil
}

func registerTickets(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "support-tickets", Method: "GET", Path: "/api/support/tickets",
		Summary: "This installation's support tickets and the answers to them",
	}, func(ctx context.Context, in *AccessActionInput) (*TicketListOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		l, err := s.getLicence(ctx)
		if err != nil {
			return nil, internalError("read licence", err)
		}
		list, err := s.listTickets(ctx, l)
		if err != nil {
			return nil, humaVendorError(err)
		}
		return &TicketListOutput{Body: list}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "support-ticket-open", Method: "POST", Path: "/api/support/tickets",
		Summary: "Send a support ticket to the vendor",
	}, func(ctx context.Context, in *NewTicketInput) (*NewTicketOutput, error) {
		email, err := s.requireAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		l, err := s.getLicence(ctx)
		if err != nil {
			return nil, internalError("read licence", err)
		}
		if !s.accessAvailable(l) {
			return nil, huma.Error400BadRequest("Support tickets need a licence. Enter your licence key in About first.")
		}
		attached := false
		if in.Body.AttachFile {
			// The support file goes first so the ticket can point at it. A file
			// sent a moment ago is still fresh; any other failure just means the
			// ticket goes without one — the question matters more.
			if err := s.postSupportFile(ctx, l, s.buildDiagnostics(ctx)); err == nil || errors.Is(err, errFileTooSoon) {
				attached = true
			}
		}
		severity := "normal"
		if in.Body.Urgent {
			severity = "urgent"
		}
		var out NewTicketOutput
		err = s.vendorCall(ctx, l, "POST", "/api/tickets", map[string]any{
			"title": in.Body.Title, "body": in.Body.Text, "severity": severity, "attach_file": attached,
		}, &out.Body)
		if err != nil {
			return nil, humaVendorError(err)
		}
		s.Audit.Record(audit.Entry{Actor: email, ActorKind: "admin", Action: "open-support-ticket", Target: strconv.FormatInt(out.Body.ID, 10), IP: in.ClientIP, Status: 200})
		return &out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "support-ticket-reply", Method: "POST", Path: "/api/support/tickets/{id}/messages",
		Summary: "Add a message to one of this installation's support tickets",
	}, func(ctx context.Context, in *TicketReplyInput) (*ModuleActionOutput, error) {
		email, err := s.requireAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		l, err := s.getLicence(ctx)
		if err != nil {
			return nil, internalError("read licence", err)
		}
		if !s.accessAvailable(l) {
			return nil, huma.Error400BadRequest("Support tickets need a licence. Enter your licence key in About first.")
		}
		path := "/api/tickets/" + url.PathEscape(strconv.FormatInt(in.ID, 10)) + "/messages"
		if err := s.vendorCall(ctx, l, "POST", path, map[string]string{"body": in.Body.Text}, nil); err != nil {
			return nil, humaVendorError(err)
		}
		s.Audit.Record(audit.Entry{Actor: email, ActorKind: "admin", Action: "reply-support-ticket", Target: strconv.FormatInt(in.ID, 10), IP: in.ClientIP, Status: http.StatusOK})
		out := &ModuleActionOutput{}
		out.Body.Success = true
		return out, nil
	})
}
