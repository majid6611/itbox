package api

import (
	"context"
	"log"

	"github.com/danielgtaylor/huma/v2"
)

// Light or dark pages is each person's own choice, apart from the company's
// colour theme. kind is adminLanguage or employeeLanguage, as for languages.
func (s *Server) darkMode(ctx context.Context, kind, name string) bool {
	var dark bool
	if err := s.DB.QueryRow(ctx, `SELECT EXISTS (SELECT FROM user_dark_mode WHERE kind = $1 AND name = $2)`, kind, name).Scan(&dark); err != nil {
		log.Printf("dark mode of %s %s: %v", kind, name, err)
	}
	return dark
}

func (s *Server) setDarkMode(ctx context.Context, kind, name string, dark bool) error {
	query := `DELETE FROM user_dark_mode WHERE kind = $1 AND name = $2`
	if dark {
		query = `INSERT INTO user_dark_mode (kind, name) VALUES ($1, $2) ON CONFLICT DO NOTHING`
	}
	if _, err := s.DB.Exec(ctx, query, kind, name); err != nil {
		return internalError("save dark mode", err)
	}
	return nil
}

type DarkModeBody struct {
	Dark bool `json:"dark"`
}

type SetDarkModeInput struct {
	SessionToken string `cookie:"itp_session"`
	Body         DarkModeBody
}

type SetPortalDarkModeInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	Body         DarkModeBody
}

type SetDarkModeOutput struct {
	Body DarkModeBody
}

func registerDarkMode(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "set-my-dark-mode",
		Method:      "PUT",
		Path:        "/api/auth/me/dark",
		Summary:     "Choose light or dark pages (admin)",
	}, func(ctx context.Context, in *SetDarkModeInput) (*SetDarkModeOutput, error) {
		email, err := s.requireAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		if err := s.setDarkMode(ctx, adminLanguage, email, in.Body.Dark); err != nil {
			return nil, err
		}
		return &SetDarkModeOutput{Body: in.Body}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "portal-set-my-dark-mode",
		Method:      "PUT",
		Path:        "/api/portal/me/dark",
		Summary:     "Choose light or dark pages (employee)",
	}, func(ctx context.Context, in *SetPortalDarkModeInput) (*SetDarkModeOutput, error) {
		username, err := s.requireEmployeeAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		if err := s.setDarkMode(ctx, employeeLanguage, username, in.Body.Dark); err != nil {
			return nil, err
		}
		return &SetDarkModeOutput{Body: in.Body}, nil
	})
}
