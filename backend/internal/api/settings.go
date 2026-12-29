package api

import (
	"context"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"it-platform/backend/internal/acme"
	"it-platform/backend/internal/modules"
	"it-platform/backend/internal/proxy"
	"it-platform/backend/internal/version"
)

type GetSettingsInput struct {
	SessionToken string `cookie:"itp_session"`
}

type GetSettingsOutput struct {
	Body struct {
		BaseDomain      string `json:"base_domain"`
		Theme           string `json:"theme"`
		PlatformVersion string `json:"platform_version"`
		HTTPS           bool   `json:"https"`
		AlertWebhook    string `json:"alert_webhook"`
		BrandName       string `json:"brand_name" doc:"the name shown in the header and login screens"`
		Language        string `json:"language" doc:"the company's UI language"`
		// TimeZone is the chosen zone ("" = the server's); ServerTime is the
		// server's own clock, so the admin can see what that default means.
		TimeZone   string `json:"time_zone"`
		ServerTime string `json:"server_time"`
		// CertMode is where HTTPS certificates come from: "local" (the
		// platform's own authority) or "upload". Cert describes the uploaded
		// one (absent for "local").
		CertMode string          `json:"cert_mode"`
		Cert     *proxy.CertInfo `json:"cert,omitempty"`
		// LetsEncrypt is the saved Let's Encrypt setup (never its secrets);
		// DNSProviders lists what can be chosen for the DNS challenge.
		LetsEncrypt  *modules.LetsEncryptStatus `json:"lets_encrypt,omitempty"`
		DNSProviders []acme.ProviderInfo        `json:"dns_providers"`
	}
}

type SetCertificateInput struct {
	SessionToken string `cookie:"itp_session"`
	Body         struct {
		Mode string `json:"mode" doc:"local, upload, acme-dns or acme-http"`
		// For "acme-dns" / "acme-http": an email for Let's Encrypt's warnings;
		// for "acme-dns" also the DNS provider and its credentials (a blank
		// credential keeps the saved one).
		Email          string            `json:"email,omitempty"`
		DNSProvider    string            `json:"dns_provider,omitempty"`
		DNSCredentials map[string]string `json:"dns_credentials,omitempty"`
		// For "upload": the certificate (with its chain, if any) and its
		// private key, both PEM text.
		CertPEM string `json:"cert_pem,omitempty"`
		KeyPEM  string `json:"key_pem,omitempty"`
	}
}

type UpdateSettingsInput struct {
	SessionToken string `cookie:"itp_session"`
	Body         struct {
		BaseDomain string `json:"base_domain"`
		Theme      string `json:"theme"`
		// Optional: left out, HTTPS mode stays as it is.
		HTTPS *bool `json:"https,omitempty"`
		// Optional too: left out, the alert address stays as it is ("" turns
		// alerts off).
		AlertWebhook *string `json:"alert_webhook,omitempty"`
		// Optional too: the company or product name ("" goes back to the default).
		BrandName *string `json:"brand_name,omitempty"`
		// Optional too: the company's UI language.
		Language *string `json:"language,omitempty"`
		// Optional too: the office's time zone ("" = the server's).
		TimeZone *string `json:"time_zone,omitempty"`
	}
}

func (s *Server) fillTimeZone(out *GetSettingsOutput) {
	out.Body.TimeZone = s.Modules.TimeZone()
	out.Body.ServerTime = time.Now().Format("15:04 (UTC-07:00)")
}

// fillCert adds the certificate source and, for an uploaded one, what it is.
func (s *Server) fillCert(ctx context.Context, out *GetSettingsOutput) {
	out.Body.CertMode = s.Modules.CertMode()
	if info, err := s.Modules.CertDetails(ctx); err == nil {
		out.Body.Cert = info
	}
	out.Body.LetsEncrypt = s.Modules.LetsEncrypt(ctx)
	out.Body.DNSProviders = acme.Providers()
}

type CACertOutput struct {
	ContentType string `header:"Content-Type"`
	Disposition string `header:"Content-Disposition"`
	Body        []byte
}

type GetThemeOutput struct {
	Body struct {
		Theme    string `json:"theme"`
		Name     string `json:"name" doc:"the name to show in the header and login screens"`
		Language string `json:"language" doc:"the company's UI language"`
	}
}

func registerSettings(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "get-settings",
		Method:      "GET",
		Path:        "/api/settings",
		Summary:     "Get platform-wide settings",
	}, func(ctx context.Context, in *GetSettingsInput) (*GetSettingsOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		out := &GetSettingsOutput{}
		out.Body.BaseDomain = s.Modules.BaseDomain()
		out.Body.Theme = s.Modules.Theme()
		out.Body.PlatformVersion = version.Version
		out.Body.HTTPS = s.Modules.HTTPS()
		out.Body.AlertWebhook = s.alertWebhook(ctx)
		out.Body.BrandName = s.brandName(ctx)
		out.Body.Language = s.companyLanguage(ctx)
		s.fillTimeZone(out)
		s.fillCert(ctx, out)
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "update-settings",
		Method:      "POST",
		Path:        "/api/settings",
		Summary:     "Update platform-wide settings",
	}, func(ctx context.Context, in *UpdateSettingsInput) (*GetSettingsOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		domain := strings.ToLower(strings.TrimSpace(in.Body.BaseDomain))
		if domain == "" {
			return nil, huma.Error400BadRequest("domain can't be empty")
		}
		if strings.ContainsAny(domain, " /:\\") {
			return nil, huma.Error400BadRequest("just the domain, e.g. company.example.com — no https://, no path, no port")
		}
		if in.Body.Theme != "slate" && in.Body.Theme != "stone" {
			return nil, huma.Error400BadRequest(`theme must be "slate" or "stone"`)
		}
		if in.Body.Language != nil && !languages[*in.Body.Language] {
			return nil, huma.Error400BadRequest("unsupported language")
		}
		if err := s.Modules.SetBaseDomain(ctx, domain); err != nil {
			return nil, internalError("save domain", err)
		}
		if err := s.Modules.SetTheme(ctx, in.Body.Theme); err != nil {
			return nil, internalError("save theme", err)
		}
		if in.Body.AlertWebhook != nil {
			hook := strings.TrimSpace(*in.Body.AlertWebhook)
			if err := validWebhook(hook); err != nil {
				return nil, huma.Error400BadRequest(err.Error())
			}
			if _, err := s.DB.Exec(ctx, `UPDATE platform_settings SET alert_webhook = $1 WHERE id = true`, hook); err != nil {
				return nil, internalError("save alert address", err)
			}
		}
		if in.Body.BrandName != nil {
			name, err := cleanBrandName(*in.Body.BrandName)
			if err != nil {
				return nil, huma.Error400BadRequest(err.Error())
			}
			if _, err := s.DB.Exec(ctx, `UPDATE platform_settings SET brand_name = $1 WHERE id = true`, name); err != nil {
				return nil, internalError("save name", err)
			}
		}
		if in.Body.Language != nil {
			if _, err := s.DB.Exec(ctx, `UPDATE platform_settings SET language = $1 WHERE id = true`, *in.Body.Language); err != nil {
				return nil, internalError("save language", err)
			}
		}
		if tz := in.Body.TimeZone; tz != nil && *tz != s.Modules.TimeZone() {
			if err := s.Modules.SetTimeZone(ctx, *tz); err != nil {
				return nil, huma.Error400BadRequest(err.Error())
			}
		}
		if in.Body.HTTPS != nil && *in.Body.HTTPS != s.Modules.HTTPS() {
			if err := s.Modules.SetHTTPS(ctx, *in.Body.HTTPS); err != nil {
				return nil, internalError("switch https", err)
			}
		}
		out := &GetSettingsOutput{}
		out.Body.BaseDomain = domain
		out.Body.Theme = in.Body.Theme
		out.Body.PlatformVersion = version.Version
		out.Body.HTTPS = s.Modules.HTTPS()
		out.Body.AlertWebhook = s.alertWebhook(ctx)
		out.Body.BrandName = s.brandName(ctx)
		out.Body.Language = s.companyLanguage(ctx)
		s.fillTimeZone(out)
		s.fillCert(ctx, out)
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "set-certificate",
		Method:      "PUT",
		Path:        "/api/settings/certificate",
		Summary:     "Choose where HTTPS certificates come from: the platform's own authority, or a certificate you upload",
	}, func(ctx context.Context, in *SetCertificateInput) (*GetSettingsOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		switch in.Body.Mode {
		case modules.CertLocal:
			if err := s.Modules.UseLocalAuthority(ctx); err != nil {
				return nil, internalError("switch certificate source", err)
			}
		case modules.CertUpload:
			if _, err := s.Modules.UseUploadedCertificate(ctx, []byte(in.Body.CertPEM), []byte(in.Body.KeyPEM)); err != nil {
				return nil, huma.Error400BadRequest(err.Error())
			}
		case modules.CertACMEDNS, modules.CertACMEHTTP:
			challenge := acme.DNS
			if in.Body.Mode == modules.CertACMEHTTP {
				challenge = acme.HTTP
			}
			// Issuing can take a minute or two (DNS records have to spread).
			if err := s.Modules.UseLetsEncrypt(ctx, modules.LetsEncryptSettings{
				Email: in.Body.Email, Challenge: challenge,
				DNSProvider: in.Body.DNSProvider, DNSCredentials: in.Body.DNSCredentials,
			}); err != nil {
				return nil, huma.Error400BadRequest(err.Error())
			}
		default:
			return nil, huma.Error400BadRequest(`mode must be "local", "upload", "acme-dns" or "acme-http"`)
		}
		out := &GetSettingsOutput{}
		out.Body.BaseDomain = s.Modules.BaseDomain()
		out.Body.Theme = s.Modules.Theme()
		out.Body.PlatformVersion = version.Version
		out.Body.HTTPS = s.Modules.HTTPS()
		out.Body.AlertWebhook = s.alertWebhook(ctx)
		out.Body.BrandName = s.brandName(ctx)
		out.Body.Language = s.companyLanguage(ctx)
		s.fillTimeZone(out)
		s.fillCert(ctx, out)
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "test-alert",
		Method:      "POST",
		Path:        "/api/settings/test-alert",
		Summary:     "Send a test message to the alert address",
	}, func(ctx context.Context, in *GetSettingsInput) (*ModuleActionOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		hook := s.alertWebhook(ctx)
		if hook == "" {
			return nil, huma.Error400BadRequest("set an alert address first")
		}
		if err := postWebhook(ctx, hook, "["+s.Modules.BaseDomain()+"] Test message from ITBOX — alerts are working."); err != nil {
			return nil, huma.Error502BadGateway("the alert address didn't accept the message: " + err.Error())
		}
		out := &ModuleActionOutput{}
		out.Body.Success = true
		return out, nil
	})

	// Unauthenticated on purpose: it is the public half of the platform's
	// certificate authority, and a device that doesn't trust the platform yet
	// has no session to fetch it with. Nothing secret is in it.
	huma.Register(api, huma.Operation{
		OperationID: "get-ca-certificate",
		Method:      "GET",
		Path:        "/api/ca.crt",
		Summary:     "Download the certificate to install on devices so they trust the platform's HTTPS",
	}, func(ctx context.Context, in *struct{}) (*CACertOutput, error) {
		pem, err := s.Modules.CACertPEM(ctx)
		if err != nil {
			return nil, internalError("certificate authority", err)
		}
		return &CACertOutput{ContentType: "application/x-x509-ca-cert", Disposition: `attachment; filename="it-platform-ca.crt"`, Body: pem}, nil
	})

	// Unauthenticated on purpose — both login screens and the employee
	// portal (no admin session) need to know the active theme before
	// there's any session to check.
	huma.Register(api, huma.Operation{
		OperationID: "get-theme",
		Method:      "GET",
		Path:        "/api/theme",
		Summary:     "Get the platform's active color theme",
	}, func(ctx context.Context, in *struct{}) (*GetThemeOutput, error) {
		out := &GetThemeOutput{}
		out.Body.Theme = s.Modules.Theme()
		out.Body.Name = s.brandName(ctx)
		out.Body.Language = s.companyLanguage(ctx)
		return out, nil
	})
}
