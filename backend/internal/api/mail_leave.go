package api

import "context"

// forgetMail removes a deleted user's mail accounts from the Email module, so
// a new person given the same username does not inherit them. The module then
// drops its copies of their mail; nothing at the provider is touched. Does
// nothing when the module was never installed.
func (s *Server) forgetMail(ctx context.Context, username string) error {
	var installed bool
	if err := s.DB.QueryRow(ctx, `SELECT to_regclass('mail_accounts') IS NOT NULL`).Scan(&installed); err != nil || !installed {
		return err
	}
	_, err := s.DB.Exec(ctx, `DELETE FROM mail_accounts WHERE username = $1`, username)
	return err
}
