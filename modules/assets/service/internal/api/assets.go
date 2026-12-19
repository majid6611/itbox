package api

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
)

// kinds are the types of equipment the list offers.
var kinds = map[string]bool{
	"laptop": true, "desktop": true, "phone": true, "tablet": true,
	"printer": true, "network": true, "other": true,
}

// soonDays is how far ahead a warranty end is flagged.
const soonDays = 60

type Asset struct {
	ID           int    `json:"id"`
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	AssignedTo   string `json:"assigned_to"`
	Serial       string `json:"serial"`
	Purchased    string `json:"purchased"`     // YYYY-MM-DD or ""
	WarrantyEnds string `json:"warranty_ends"` // YYYY-MM-DD or ""
	Notes        string `json:"notes"`
	// Warranty is "expired", "soon" (ends within two months), "ok", or ""
	// when no end date is recorded.
	Warranty string `json:"warranty"`
}

type AssetBody struct {
	Name         string `json:"name"`
	Kind         string `json:"kind,omitempty"`
	AssignedTo   string `json:"assigned_to,omitempty"`
	Serial       string `json:"serial,omitempty"`
	Purchased    string `json:"purchased,omitempty"`
	WarrantyEnds string `json:"warranty_ends,omitempty"`
	Notes        string `json:"notes,omitempty"`
}

// warrantyState compares a warranty end date with today.
func warrantyState(ends string, today time.Time) string {
	if ends == "" {
		return ""
	}
	d, err := time.Parse("2006-01-02", ends)
	if err != nil {
		return ""
	}
	today = time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	switch {
	case d.Before(today):
		return "expired"
	case d.Before(today.AddDate(0, 0, soonDays+1)):
		return "soon"
	}
	return "ok"
}

func oneLine(s string) string {
	return strings.TrimSpace(strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(s))
}

func validDate(s string) bool {
	if s == "" {
		return true
	}
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

// clean trims what was submitted and rejects what the list can't hold.
func clean(b AssetBody) (AssetBody, error) {
	b.Name = oneLine(b.Name)
	b.AssignedTo = oneLine(b.AssignedTo)
	b.Serial = oneLine(b.Serial)
	b.Notes = strings.TrimSpace(b.Notes)
	if b.Kind == "" {
		b.Kind = "other"
	}
	switch {
	case b.Name == "":
		return b, huma.Error400BadRequest("a name is required")
	case !kinds[b.Kind]:
		return b, huma.Error400BadRequest("unknown kind of equipment")
	case utf8.RuneCountInString(b.Name) > 200 || utf8.RuneCountInString(b.AssignedTo) > 200 || utf8.RuneCountInString(b.Serial) > 200:
		return b, huma.Error400BadRequest("name, assigned to and serial number can be at most 200 characters")
	case utf8.RuneCountInString(b.Notes) > 2000:
		return b, huma.Error400BadRequest("notes can be at most 2000 characters")
	case !validDate(b.Purchased) || !validDate(b.WarrantyEnds):
		return b, huma.Error400BadRequest("dates must look like 2026-12-31")
	}
	return b, nil
}

type AdminInput struct {
	SessionToken string `cookie:"itp_session"`
}

type ListOutput struct {
	Body struct {
		Assets []Asset `json:"assets"`
	}
}

type CreateInput struct {
	SessionToken string `cookie:"itp_session"`
	Body         AssetBody
}

type CreateOutput struct {
	Body struct {
		ID int `json:"id"`
	}
}

type UpdateInput struct {
	SessionToken string `cookie:"itp_session"`
	ID           int    `path:"id"`
	Body         AssetBody
}

type RefInput struct {
	SessionToken string `cookie:"itp_session"`
	ID           int    `path:"id"`
}

type OKOutput struct {
	Body struct {
		Success bool `json:"success"`
	}
}

// nullDate turns "" into SQL NULL.
func nullDate(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func registerAssets(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "list-assets",
		Method:      "GET",
		Path:        "/api/assets/items",
		Summary:     "List the company's equipment",
	}, func(ctx context.Context, in *AdminInput) (*ListOutput, error) {
		if err := s.requireAdmin(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		rows, err := s.DB.Query(ctx, `
			SELECT id, name, kind, assigned_to, serial,
			       COALESCE(to_char(purchased, 'YYYY-MM-DD'), ''),
			       COALESCE(to_char(warranty_ends, 'YYYY-MM-DD'), ''), notes
			FROM inventory_assets ORDER BY lower(name), id`)
		if err != nil {
			return nil, internalError("list equipment", err)
		}
		defer rows.Close()
		out := &ListOutput{}
		out.Body.Assets = []Asset{}
		now := time.Now()
		for rows.Next() {
			var a Asset
			if err := rows.Scan(&a.ID, &a.Name, &a.Kind, &a.AssignedTo, &a.Serial, &a.Purchased, &a.WarrantyEnds, &a.Notes); err != nil {
				return nil, internalError("read equipment", err)
			}
			a.Warranty = warrantyState(a.WarrantyEnds, now)
			out.Body.Assets = append(out.Body.Assets, a)
		}
		if err := rows.Err(); err != nil {
			return nil, internalError("list equipment", err)
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "create-asset",
		Method:      "POST",
		Path:        "/api/assets/items",
		Summary:     "Add a piece of equipment",
	}, func(ctx context.Context, in *CreateInput) (*CreateOutput, error) {
		if err := s.requireAdmin(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		b, err := clean(in.Body)
		if err != nil {
			return nil, err
		}
		out := &CreateOutput{}
		err = s.DB.QueryRow(ctx, `
			INSERT INTO inventory_assets (name, kind, assigned_to, serial, purchased, warranty_ends, notes)
			VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
			b.Name, b.Kind, b.AssignedTo, b.Serial, nullDate(b.Purchased), nullDate(b.WarrantyEnds), b.Notes).Scan(&out.Body.ID)
		if err != nil {
			return nil, internalError("add equipment", err)
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "update-asset",
		Method:      "PUT",
		Path:        "/api/assets/items/{id}",
		Summary:     "Change a piece of equipment",
	}, func(ctx context.Context, in *UpdateInput) (*OKOutput, error) {
		if err := s.requireAdmin(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		b, err := clean(in.Body)
		if err != nil {
			return nil, err
		}
		tag, err := s.DB.Exec(ctx, `
			UPDATE inventory_assets SET name=$2, kind=$3, assigned_to=$4, serial=$5, purchased=$6, warranty_ends=$7, notes=$8, updated_at=now()
			WHERE id=$1`,
			in.ID, b.Name, b.Kind, b.AssignedTo, b.Serial, nullDate(b.Purchased), nullDate(b.WarrantyEnds), b.Notes)
		if err != nil {
			return nil, internalError("save equipment", err)
		}
		if tag.RowsAffected() == 0 {
			return nil, huma.Error404NotFound("no such equipment")
		}
		out := &OKOutput{}
		out.Body.Success = true
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "delete-asset",
		Method:      "DELETE",
		Path:        "/api/assets/items/{id}",
		Summary:     "Remove a piece of equipment from the list",
	}, func(ctx context.Context, in *RefInput) (*OKOutput, error) {
		if err := s.requireAdmin(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		if _, err := s.DB.Exec(ctx, `DELETE FROM inventory_assets WHERE id=$1`, in.ID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, internalError("remove equipment", err)
		}
		out := &OKOutput{}
		out.Body.Success = true
		return out, nil
	})
}
