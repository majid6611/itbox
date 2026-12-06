package api

import (
	"context"

	"github.com/danielgtaylor/huma/v2"
)

type VpnInternetOutput struct {
	Body struct {
		Available bool `json:"available"`
		Enabled   bool `json:"enabled"`
	}
}

type SaveVpnInternetInput struct {
	SessionToken string `cookie:"itp_session"`
	Body         struct {
		Enabled bool `json:"enabled"`
	}
}

type GetVpnInternetInput struct {
	SessionToken string `cookie:"itp_session"`
}

func registerVpnInternet(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "get-vpn-internet",
		Method:      "GET",
		Path:        "/api/vpn/internet",
		Summary:     "Whether VPN devices send all internet traffic through this server",
	}, func(ctx context.Context, in *GetVpnInternetInput) (*VpnInternetOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		out := &VpnInternetOutput{}
		_, available, err := s.netbirdClient(ctx)
		if err != nil {
			return nil, internalError("check vpn module", err)
		}
		out.Body.Available = available
		if err := s.DB.QueryRow(ctx, `SELECT vpn_internet FROM platform_settings WHERE id = true`).Scan(&out.Body.Enabled); err != nil {
			return nil, internalError("load vpn internet setting", err)
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "save-vpn-internet",
		Method:      "PUT",
		Path:        "/api/vpn/internet",
		Summary:     "Send VPN devices' internet traffic through this server, or not",
	}, func(ctx context.Context, in *SaveVpnInternetInput) (*VpnInternetOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		if _, err := s.DB.Exec(ctx, `UPDATE platform_settings SET vpn_internet = $1 WHERE id = true`, in.Body.Enabled); err != nil {
			return nil, internalError("save vpn internet setting", err)
		}
		if err := s.syncGatewayRoutes(ctx); err != nil {
			return nil, internalError("update vpn routes", err)
		}
		out := &VpnInternetOutput{}
		out.Body.Available = true
		out.Body.Enabled = in.Body.Enabled
		return out, nil
	})
}
