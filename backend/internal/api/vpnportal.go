package api

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

type PortalVpnInput struct {
	SessionToken string `cookie:"itp_employee_session"`
}

type PortalVpnOutput struct {
	Body struct {
		// Available: the VPN is installed and the admin has turned it on
		// for this person.
		Available bool `json:"available"`
		// KeyExpiresAt is when the one-time key in their setup file stops
		// working; empty when they sign in with a password (2FA mode).
		KeyExpiresAt string `json:"key_expires_at,omitempty"`
		KeyExpired   bool   `json:"key_expired"`
	}
}

// registerVpnPortal lets an employee fetch their own VPN setup file once an
// admin has turned VPN access on for them, so the admin doesn't have to pass
// the file around. It adds no power: the admin still decides who has access,
// and each new device still waits for the admin's approval.
func registerVpnPortal(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "portal-vpn",
		Method:      "GET",
		Path:        "/api/portal/vpn",
		Summary:     "Whether the employee has VPN access, and when their setup key runs out",
	}, func(ctx context.Context, in *PortalVpnInput) (*PortalVpnOutput, error) {
		username, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		out := &PortalVpnOutput{}
		if _, ok, err := s.netbirdClient(ctx); err != nil || !ok {
			return out, nil
		}
		var expires *time.Time
		var login bool
		err = s.DB.QueryRow(ctx, `SELECT key_expires_at, nb_user_id <> '' FROM vpn_access WHERE username = $1`, username).Scan(&expires, &login)
		if err != nil {
			return out, nil // no access given
		}
		out.Body.Available = true
		if expires != nil && !login {
			out.Body.KeyExpiresAt = expires.UTC().Format(time.RFC3339)
			out.Body.KeyExpired = !expires.After(time.Now())
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "portal-vpn-setup-file",
		Method:      "GET",
		Path:        "/api/portal/vpn/setup-file",
		Summary:     "Download your own VPN setup file",
	}, func(ctx context.Context, in *PortalVpnInput) (*huma.StreamResponse, error) {
		username, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		var expires *time.Time
		var login bool
		if err := s.DB.QueryRow(ctx, `SELECT key_expires_at, nb_user_id <> '' FROM vpn_access WHERE username = $1`, username).Scan(&expires, &login); err != nil {
			return nil, huma.Error404NotFound("VPN access hasn't been turned on for you — ask your admin")
		}
		if !login && expires != nil && !expires.After(time.Now()) {
			return nil, huma.Error410Gone("your setup key has expired — ask your admin for a new one")
		}
		text, err := s.vpnSetupText(ctx, username)
		if err != nil {
			return nil, err
		}
		return &huma.StreamResponse{
			Body: func(hctx huma.Context) {
				hctx.SetHeader("Content-Type", "text/plain; charset=utf-8")
				hctx.SetHeader("Cache-Control", "private, no-store")
				hctx.SetHeader("Content-Disposition", fmt.Sprintf(`attachment; filename="vpn-setup-%s.txt"`, strings.ReplaceAll(username, `"`, "")))
				hctx.BodyWriter().Write([]byte(text))
			},
		}, nil
	})
}

// vpnApprovalHealth reports devices that have joined the VPN but cannot
// reach anything yet because nobody has approved them — otherwise the person
// just sees "connected" and nothing working, and the admin never hears.
func (s *Server) vpnApprovalHealth(ctx context.Context) (HealthCheck, bool) {
	nb, ok, err := s.netbirdClient(ctx)
	if err != nil || !ok {
		return HealthCheck{}, false
	}
	peers, err := nb.ListPeers(ctx)
	if err != nil {
		return HealthCheck{}, false
	}
	var waiting []string
	for _, p := range peers {
		approved := false
		for _, g := range p.Groups {
			if g.Name == "vpn-approved" {
				approved = true
			}
		}
		if !approved {
			waiting = append(waiting, p.Name+" ("+deviceOwner(p)+")")
		}
	}
	return vpnWaitingCheck(waiting), true
}

// vpnWaitingCheck names the waiting devices to the admin, not to the vendor.
func vpnWaitingCheck(waiting []string) HealthCheck {
	if len(waiting) == 0 {
		return HealthCheck{Name: "VPN devices", Status: "ok", Detail: "Every device is approved"}
	}
	noun := "device is"
	if len(waiting) > 1 {
		noun = "devices are"
	}
	count := fmt.Sprintf("%d %s waiting for approval", len(waiting), noun)
	return HealthCheck{Name: "VPN devices", Status: "warn", shared: count,
		Detail: count + " on the VPN page: " + strings.Join(waiting, ", ")}
}
