package api

import (
	"context"
	"log"

	"github.com/danielgtaylor/huma/v2"
)

// The UI languages the frontend ships (frontend/src/i18n). Adding one there
// means adding its code here.
var languages = map[string]bool{"en": true, "fr": true, "es": true, "fa": true}

const (
	adminLanguage    = "admin"
	employeeLanguage = "employee"
)

// companyLanguage is the language for everyone who hasn't chosen their own:
// what the admin saved, else what the installer asked for, else English.
func (s *Server) companyLanguage(ctx context.Context) string {
	var saved string
	if err := s.DB.QueryRow(ctx, `SELECT language FROM platform_settings WHERE id = true`).Scan(&saved); err == nil && languages[saved] {
		return saved
	}
	if languages[s.DefaultLanguage] {
		return s.DefaultLanguage
	}
	return "en"
}

// personalLanguage is someone's own choice, "" if they follow the company's.
func (s *Server) personalLanguage(ctx context.Context, kind, name string) string {
	var l string
	if err := s.DB.QueryRow(ctx, `SELECT language FROM user_languages WHERE kind = $1 AND name = $2`, kind, name).Scan(&l); err != nil || !languages[l] {
		return ""
	}
	return l
}

// setPersonalLanguage saves a choice; "" goes back to the company's.
func (s *Server) setPersonalLanguage(ctx context.Context, kind, name, language string) error {
	if language == "" {
		return s.forgetLanguage(ctx, kind, name)
	}
	if !languages[language] {
		return huma.Error400BadRequest("unsupported language")
	}
	if _, err := s.DB.Exec(ctx, `INSERT INTO user_languages (kind, name, language) VALUES ($1, $2, $3)
		ON CONFLICT (kind, name) DO UPDATE SET language = $3`, kind, name, language); err != nil {
		return internalError("save language", err)
	}
	return nil
}

func (s *Server) forgetLanguage(ctx context.Context, kind, name string) error {
	if _, err := s.DB.Exec(ctx, `DELETE FROM user_languages WHERE kind = $1 AND name = $2`, kind, name); err != nil {
		log.Printf("forget language of %s %s: %v", kind, name, err)
		return internalError("save language", err)
	}
	return nil
}

type LanguageBody struct {
	Language string `json:"language" doc:"en, fr, es or fa; empty follows the company language"`
}

type SetLanguageInput struct {
	SessionToken string `cookie:"itp_session"`
	Body         LanguageBody
}

type SetPortalLanguageInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	Body         LanguageBody
}

type SetLanguageOutput struct {
	Body LanguageBody
}

func registerLanguage(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "set-my-language",
		Method:      "PUT",
		Path:        "/api/auth/me/language",
		Summary:     "Choose your own language (admin)",
	}, func(ctx context.Context, in *SetLanguageInput) (*SetLanguageOutput, error) {
		email, err := s.requireAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		if err := s.setPersonalLanguage(ctx, adminLanguage, email, in.Body.Language); err != nil {
			return nil, err
		}
		return &SetLanguageOutput{Body: in.Body}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "portal-set-my-language",
		Method:      "PUT",
		Path:        "/api/portal/me/language",
		Summary:     "Choose your own language (employee)",
	}, func(ctx context.Context, in *SetPortalLanguageInput) (*SetLanguageOutput, error) {
		username, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		if err := s.setPersonalLanguage(ctx, employeeLanguage, username, in.Body.Language); err != nil {
			return nil, err
		}
		return &SetLanguageOutput{Body: in.Body}, nil
	})
}
