package api

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"it-platform/backend/internal/audit"
	"it-platform/backend/internal/auth"
)

type LoginInput struct {
	// Set by nginx (see proxy/nginx.go's proxy_set_header X-Real-IP) —
	// used only to key the login rate limiter below, never trusted for
	// anything security-sensitive beyond that.
	ClientIP string `header:"X-Real-IP"`
	// See secureCookie's doc comment.
	ForwardedProto string `header:"X-Forwarded-Proto"`
	Body           struct {
		Email    string `json:"email" format:"email"`
		Password string `json:"password"`
	}
}

type LoginOutput struct {
	SetCookie string `header:"Set-Cookie"`
	Body      struct {
		Email    string `json:"email"`
		Language string `json:"language" doc:"own choice; empty follows the company"`
		Dark     bool   `json:"dark"`
	}
}

type LogoutInput struct {
	SessionToken   string `cookie:"itp_session"`
	ForwardedProto string `header:"X-Forwarded-Proto"`
}

type LogoutOutput struct {
	SetCookie string `header:"Set-Cookie"`
	Body      struct {
		Success bool `json:"success"`
	}
}

type ChangeAdminPasswordInput struct {
	SessionToken string `cookie:"itp_session"`
	ClientIP     string `header:"X-Real-IP"`
	Body         struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
}

type MeInput struct {
	SessionToken string `cookie:"itp_session"`
}

type MeOutput struct {
	Body struct {
		Email    string `json:"email"`
		Language string `json:"language" doc:"own choice; empty follows the company"`
		Dark     bool   `json:"dark"`
	}
}

func registerAuth(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "login",
		Method:      "POST",
		Path:        "/api/auth/login",
		Summary:     "Log in as an admin",
	}, func(ctx context.Context, in *LoginInput) (*LoginOutput, error) {
		key := rateLimitKey(in.ClientIP)
		if !s.adminLoginLimiter.Allowed(key) {
			s.Audit.Record(audit.Entry{Actor: in.Body.Email, ActorKind: "admin", Action: "login-blocked", IP: in.ClientIP, Status: 429})
			return nil, huma.Error429TooManyRequests("too many failed login attempts — try again later")
		}
		token, err := s.Auth.Login(ctx, in.Body.Email, in.Body.Password)
		if err != nil {
			s.adminLoginLimiter.RecordFailure(key)
			s.Audit.Record(audit.Entry{Actor: in.Body.Email, ActorKind: "admin", Action: "login-failed", IP: in.ClientIP, Status: 401})
			if err == auth.ErrInvalidCredentials {
				return nil, huma.Error401Unauthorized("invalid email or password")
			}
			return nil, internalError("login failed", err)
		}
		s.adminLoginLimiter.Reset(key)
		s.Audit.Record(audit.Entry{Actor: in.Body.Email, ActorKind: "admin", Action: "login", IP: in.ClientIP, Status: 200})
		out := &LoginOutput{}
		out.SetCookie = (&http.Cookie{
			Name:     sessionCookieName,
			Value:    token,
			Path:     "/",
			HttpOnly: true,
			Secure:   secureCookie(in.ForwardedProto),
			SameSite: http.SameSiteLaxMode,
			Expires:  time.Now().Add(7 * 24 * time.Hour),
		}).String()
		out.Body.Email = in.Body.Email
		out.Body.Language = s.personalLanguage(ctx, adminLanguage, in.Body.Email)
		out.Body.Dark = s.darkMode(ctx, adminLanguage, in.Body.Email)
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "logout",
		Method:      "POST",
		Path:        "/api/auth/logout",
		Summary:     "Log out",
	}, func(ctx context.Context, in *LogoutInput) (*LogoutOutput, error) {
		if err := s.Auth.Logout(ctx, in.SessionToken); err != nil {
			return nil, internalError("sign out", err)
		}
		out := &LogoutOutput{}
		out.SetCookie = (&http.Cookie{
			Name:     sessionCookieName,
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			Secure:   secureCookie(in.ForwardedProto),
			SameSite: http.SameSiteLaxMode,
			Expires:  time.Unix(0, 0),
		}).String()
		out.Body.Success = true
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "change-admin-password",
		Method:      "POST",
		Path:        "/api/auth/password",
		Summary:     "Change your own admin password — needs the current one",
	}, func(ctx context.Context, in *ChangeAdminPasswordInput) (*ModuleActionOutput, error) {
		email, err := s.requireAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		// Per admin, not per address: a stolen session shouldn't get
		// unlimited guesses at the current password.
		key := "pw:" + email
		if !s.adminLoginLimiter.Allowed(key) {
			return nil, huma.Error429TooManyRequests("too many wrong passwords — try again later")
		}
		if len(in.Body.NewPassword) < auth.MinPasswordLength {
			return nil, huma.Error400BadRequest(fmt.Sprintf("the new password must be at least %d characters", auth.MinPasswordLength))
		}
		if in.Body.NewPassword == in.Body.CurrentPassword {
			return nil, huma.Error400BadRequest("the new password is the same as the current one")
		}
		if err := s.Auth.ChangePassword(ctx, email, in.Body.CurrentPassword, in.Body.NewPassword, in.SessionToken); err != nil {
			if err == auth.ErrInvalidCredentials {
				s.adminLoginLimiter.RecordFailure(key)
				s.Audit.Record(audit.Entry{Actor: email, ActorKind: "admin", Action: "password-change-failed", IP: in.ClientIP, Status: 400})
				return nil, huma.Error400BadRequest("the current password is wrong")
			}
			return nil, internalError("change password", err)
		}
		s.adminLoginLimiter.Reset(key)
		out := &ModuleActionOutput{}
		out.Body.Success = true
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "me",
		Method:      "GET",
		Path:        "/api/auth/me",
		Summary:     "Get the current logged-in admin",
	}, func(ctx context.Context, in *MeInput) (*MeOutput, error) {
		email, err := s.requireAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		out := &MeOutput{}
		out.Body.Email = email
		out.Body.Language = s.personalLanguage(ctx, adminLanguage, email)
		out.Body.Dark = s.darkMode(ctx, adminLanguage, email)
		return out, nil
	})
}
