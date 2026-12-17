package api

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

const defaultBrandName = "IT Platform"

// brandName is what the header and login screens call this install: the name
// the admin set, or "IT Platform".
func (s *Server) brandName(ctx context.Context) string {
	var n string
	if err := s.DB.QueryRow(ctx, `SELECT brand_name FROM platform_settings WHERE id = true`).Scan(&n); err != nil || n == "" {
		return defaultBrandName
	}
	return n
}

// cleanBrandName trims the name and checks it is one short line of text.
// "" is allowed and means the default.
func cleanBrandName(s string) (string, error) {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > 60 {
		return "", errors.New("keep the name to 60 characters or fewer")
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return "", errors.New("the name must be a single line of plain text")
		}
	}
	return s, nil
}
