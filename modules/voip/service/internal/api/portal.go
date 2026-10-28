package api

import (
	"context"
	"errors"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"it-platform/voip/internal/pbx"
)

type PortalInput struct {
	SessionToken string `cookie:"itp_employee_session"`
}

type MyPhone struct {
	Number    string `json:"number"`
	Name      string `json:"name"`
	Password  string `json:"password"`
	DND       bool   `json:"dnd"`
	ForwardTo string `json:"forward_to"`
}

type SaveMyPhoneInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	Body         struct {
		DND       bool   `json:"dnd"`
		ForwardTo string `json:"forward_to"`
	}
}

type MyPhoneOutput struct {
	Body struct {
		// Nil when the admin hasn't given this employee an extension.
		Extension *MyPhone `json:"extension"`
		// ServerAddress is what the phone registers to — see serverAddress.
		ServerAddress string `json:"server_address"`
	}
}

type DirectoryOutput struct {
	Body struct {
		Entries []DirectoryEntry `json:"entries"`
	}
}

func registerPortal(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "portal-voip-me",
		Method:      "GET",
		Path:        "/api/portal/voip/me",
		Summary:     "The logged-in employee's own extension and the details to set up their phone",
	}, func(ctx context.Context, in *PortalInput) (*MyPhoneOutput, error) {
		username, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		out := &MyPhoneOutput{}
		var p MyPhone
		err = s.DB.QueryRow(ctx, `SELECT number, name, password, dnd, forward_to FROM voip_extensions WHERE username = $1`, username).
			Scan(&p.Number, &p.Name, &p.Password, &p.DND, &p.ForwardTo)
		if errors.Is(err, pgx.ErrNoRows) {
			return out, nil
		}
		if err != nil {
			return nil, internalError("load extension", err)
		}
		out.Body.Extension = &p
		out.Body.ServerAddress = s.serverAddress(ctx)
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "portal-voip-save-me",
		Method:      "PUT",
		Path:        "/api/portal/voip/me/settings",
		Summary:     "Turn do-not-disturb on or off, and set where this extension's calls are forwarded",
	}, func(ctx context.Context, in *SaveMyPhoneInput) (*ActionOutput, error) {
		username, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		to := strings.ReplaceAll(strings.TrimSpace(in.Body.ForwardTo), " ", "")
		if !pbx.ValidForward(to) {
			return nil, huma.Error400BadRequest("forward to an extension number, or a phone number (digits, optional leading +)")
		}
		var ext string
		if err := s.DB.QueryRow(ctx, `SELECT number FROM voip_extensions WHERE username = $1`, username).Scan(&ext); err != nil {
			return nil, huma.Error404NotFound("you don't have a phone extension")
		}
		if to != "" {
			if !pbx.IsOutside(to) {
				var exists bool
				if err := s.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM voip_extensions WHERE number = $1)`, to).Scan(&exists); err != nil {
					return nil, internalError("check extension", err)
				}
				if !exists {
					return nil, huma.Error400BadRequest("there's no extension " + to)
				}
				if to == ext {
					return nil, huma.Error400BadRequest("you can't forward your calls to yourself")
				}
			} else {
				st, err := s.loadSettings(ctx)
				if err != nil {
					return nil, internalError("load settings", err)
				}
				if !st.TrunkEnabled {
					return nil, huma.Error400BadRequest("this office has no outside line yet, so calls can only be forwarded to another extension")
				}
				if pbx.IsInternational(to) && !st.AllowInternational {
					return nil, huma.Error400BadRequest("calls to other countries are turned off — ask your admin")
				}
			}
		}
		if _, err := s.DB.Exec(ctx, `UPDATE voip_extensions SET dnd = $2, forward_to = $3 WHERE number = $1`, ext, in.Body.DND, to); err != nil {
			return nil, internalError("save phone settings", err)
		}
		if err := s.Apply(ctx); err != nil {
			return nil, internalError("apply config", err)
		}
		out := &ActionOutput{}
		out.Body.Success = true
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "portal-voip-directory",
		Method:      "GET",
		Path:        "/api/portal/voip/directory",
		Summary:     "Everyone's extension number, for looking up who to call",
	}, func(ctx context.Context, in *PortalInput) (*DirectoryOutput, error) {
		if _, err := s.requireEmployeeAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		rows, err := s.DB.Query(ctx, `SELECT number, name FROM voip_extensions ORDER BY name`)
		if err != nil {
			return nil, internalError("list directory", err)
		}
		defer rows.Close()
		out := &DirectoryOutput{}
		out.Body.Entries = []DirectoryEntry{}
		for rows.Next() {
			var e DirectoryEntry
			if err := rows.Scan(&e.Number, &e.Name); err != nil {
				return nil, internalError("scan directory", err)
			}
			out.Body.Entries = append(out.Body.Entries, e)
		}
		return out, rows.Err()
	})
}
