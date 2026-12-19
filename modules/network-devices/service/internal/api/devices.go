package api

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"it-platform/devices/internal/scan"
)

type Device struct {
	ID         int    `json:"id"`
	MAC        string `json:"mac"`
	IP         string `json:"ip"`
	Vendor     string `json:"vendor"`
	Name       string `json:"name"`
	Approved   bool   `json:"approved"`
	Online     bool   `json:"online"`
	PrivateMAC bool   `json:"private_mac"`
	FirstSeen  string `json:"first_seen"`
	LastSeen   string `json:"last_seen"`
}

// Scanner says whether the scanning container is doing its job.
type Scanner struct {
	OK     bool   `json:"ok"`
	At     string `json:"at"`
	Subnet string `json:"subnet"`
}

type AdminInput struct {
	SessionToken string `cookie:"itp_session"`
}

type ListOutput struct {
	Body struct {
		Devices []Device `json:"devices"`
		Scanner Scanner  `json:"scanner"`
	}
}

type DeviceBody struct {
	Name     string `json:"name,omitempty"`
	Approved bool   `json:"approved"`
}

type UpdateInput struct {
	SessionToken string `cookie:"itp_session"`
	ID           int    `path:"id"`
	Body         DeviceBody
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

func oneLine(s string) string {
	return strings.TrimSpace(strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(s))
}

// scannerState reads the scanner's file for the status line on the page.
func (s *Server) scannerState(now time.Time) Scanner {
	r := scan.Read(s.ScanFile)
	if r == nil {
		return Scanner{}
	}
	return Scanner{OK: now.Sub(r.At) < staleAfter, At: r.At.Format(time.RFC3339), Subnet: r.Subnet}
}

func registerDevices(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "list-devices",
		Method:      "GET",
		Path:        "/api/devices/items",
		Summary:     "List the devices seen on the office network",
	}, func(ctx context.Context, in *AdminInput) (*ListOutput, error) {
		if err := s.requireAdmin(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		rows, err := s.DB.Query(ctx, `
			SELECT id, mac, ip, vendor, name, approved, first_seen, last_seen
			FROM network_devices ORDER BY approved, last_seen DESC`)
		if err != nil {
			return nil, internalError("list devices", err)
		}
		defer rows.Close()
		out := &ListOutput{}
		out.Body.Devices = []Device{}
		now := time.Now()
		for rows.Next() {
			var d Device
			var first, last time.Time
			if err := rows.Scan(&d.ID, &d.MAC, &d.IP, &d.Vendor, &d.Name, &d.Approved, &first, &last); err != nil {
				return nil, internalError("read devices", err)
			}
			d.Online = now.Sub(last) < offlineAfter
			d.PrivateMAC = PrivateMAC(d.MAC)
			d.FirstSeen, d.LastSeen = first.Format(time.RFC3339), last.Format(time.RFC3339)
			out.Body.Devices = append(out.Body.Devices, d)
		}
		if err := rows.Err(); err != nil {
			return nil, internalError("list devices", err)
		}
		out.Body.Scanner = s.scannerState(now)
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "update-device",
		Method:      "PUT",
		Path:        "/api/devices/items/{id}",
		Summary:     "Name a device and approve it, or take its approval back",
	}, func(ctx context.Context, in *UpdateInput) (*OKOutput, error) {
		if err := s.requireAdmin(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		name := oneLine(in.Body.Name)
		if utf8.RuneCountInString(name) > 200 {
			return nil, huma.Error400BadRequest("the name can be at most 200 characters")
		}
		// Taking approval back re-arms the alert, so a device the admin
		// changes their mind about is flagged again.
		tag, err := s.DB.Exec(ctx, `
			UPDATE network_devices SET name = $2, approved = $3,
			       alerted = CASE WHEN $3 THEN true ELSE false END
			WHERE id = $1`, in.ID, name, in.Body.Approved)
		if err != nil {
			return nil, internalError("save device", err)
		}
		if tag.RowsAffected() == 0 {
			return nil, huma.Error404NotFound("no such device")
		}
		out := &OKOutput{}
		out.Body.Success = true
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "delete-device",
		Method:      "DELETE",
		Path:        "/api/devices/items/{id}",
		Summary:     "Forget a device (it shows up as new again if it reconnects)",
	}, func(ctx context.Context, in *RefInput) (*OKOutput, error) {
		if err := s.requireAdmin(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		if _, err := s.DB.Exec(ctx, `DELETE FROM network_devices WHERE id=$1`, in.ID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, internalError("forget device", err)
		}
		out := &OKOutput{}
		out.Body.Success = true
		return out, nil
	})
}
