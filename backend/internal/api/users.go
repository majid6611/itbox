package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"it-platform/backend/internal/directory"
	"it-platform/backend/internal/radicalefs"
	"it-platform/backend/internal/webdavfs"
)

// directoryClient returns an LDAP client if the ldap-openldap module is
// installed and running, or available=false if there's no directory to
// talk to yet.
func (s *Server) directoryClient(ctx context.Context) (client *directory.Client, available bool, err error) {
	status, ok, err := s.Modules.GetInstalled(ctx, "ldap-openldap")
	if err != nil {
		return nil, false, err
	}
	if !ok || status.Status != "running" {
		return nil, false, nil
	}
	addr := s.Modules.ServiceAddr("ldap-openldap", "openldap", 389)
	baseDN := status.Config["base_dn"]
	bindDN := fmt.Sprintf("uid=admin,%s", baseDN)
	return directory.NewClient(addr, bindDN, status.Config["admin_password"], baseDN), true, nil
}

// ensureWebdavFolders creates one or more top-level folders in the WebDAV
// module (e.g. "shared" + a new user's name, or a new group's name), if
// that module is installed and running — a no-op otherwise. Best-effort:
// the caller logs and moves on if this fails, since the LDAP account/group
// (the thing that actually matters) already exists by the time this runs.
// validUsername is deliberately strict: a username becomes a file-share
// folder name, a calendar URL and an LDAP entry, and anything outside this
// set breaks at least one of them.
var validUsername = regexp.MustCompile(`^[a-z][a-z0-9._-]{1,31}$`)

func (s *Server) ensureWebdavFolders(ctx context.Context, names ...string) error {
	status, ok, err := s.Modules.GetInstalled(ctx, "fileshare-webdav")
	if err != nil {
		return err
	}
	if !ok || status.Status != "running" {
		return nil
	}
	addr := s.Modules.ServiceAddr("fileshare-webdav", "webdav", 6065)
	client := webdavfs.NewClient("http://"+addr, status.Config["admin_username"], status.Config["admin_password"])
	for _, name := range names {
		if err := client.EnsureFolder(ctx, name); err != nil {
			return fmt.Errorf("ensure folder %s: %w", name, err)
		}
	}
	return nil
}

// webdavGroupContext gathers everything needed to (re)build WebDAV
// per-user/group access rules: every LDAP username, which group each
// belongs to, and every group name that exists.
func webdavGroupContext(client *directory.Client) (usernames []string, groupOf map[string]string, groupNames []string, err error) {
	users, err := client.ListUsers()
	if err != nil {
		return nil, nil, nil, fmt.Errorf("list users: %w", err)
	}
	groups, err := client.ListGroups()
	if err != nil {
		return nil, nil, nil, fmt.Errorf("list groups: %w", err)
	}
	groupOf = make(map[string]string, len(users))
	groupNames = make([]string, 0, len(groups))
	for _, g := range groups {
		groupNames = append(groupNames, g.Name)
		for _, m := range g.Members {
			groupOf[m] = g.Name
		}
	}
	return usernamesOf(users), groupOf, groupNames, nil
}

// syncWebdavLogin gives a user a WebDAV login matching their current LDAP
// password (or updates it) and rebuilds everyone's folder-access rules —
// no-op if the WebDAV module isn't installed. Best-effort, same reasoning
// as ensureWebdavFolders: the LDAP account is what actually matters, this
// is a convenience on top of it.
func (s *Server) syncWebdavLogin(ctx context.Context, username, password string, usernames []string, groupOf map[string]string, groupNames []string) error {
	status, ok, err := s.Modules.GetInstalled(ctx, "fileshare-webdav")
	if err != nil {
		return err
	}
	if !ok || status.Status != "running" {
		return nil
	}
	volume := s.Modules.VolumeName("fileshare-webdav", "webdav_config")
	container := s.Modules.ContainerName("fileshare-webdav", "webdav")
	return webdavfs.SyncUser(ctx, s.Docker, volume, container, username, password, usernames, groupOf, groupNames)
}

// syncCalendarLogin gives a user a Radicale login matching their current
// company password and ensures their personal calendar exists — no-op if
// calendar-radicale isn't installed. Same best-effort reasoning as
// syncWebdavLogin: it reuses the plaintext password the caller already
// has in hand at account-creation/reset time rather than generating a
// separate secret, exactly like WebDAV's own login does.
func (s *Server) syncCalendarLogin(ctx context.Context, username, password string) error {
	status, ok, err := s.Modules.GetInstalled(ctx, "calendar-radicale")
	if err != nil {
		return err
	}
	if !ok || status.Status != "running" {
		return nil
	}
	volume := s.Modules.VolumeName("calendar-radicale", "radicale_config")
	container := s.Modules.ContainerName("calendar-radicale", "radicale")
	addr := s.Modules.ServiceAddr("calendar-radicale", "radicale", 5232)
	return radicalefs.SyncUser(ctx, s.Docker, volume, container, "http://"+addr, username, password)
}

// removeCalendarLogin revokes a user's Radicale login — their calendar
// data is left alone, matching removeWebdavLogin's exact behavior.
func (s *Server) removeCalendarLogin(ctx context.Context, username string) error {
	status, ok, err := s.Modules.GetInstalled(ctx, "calendar-radicale")
	if err != nil {
		return err
	}
	if !ok || status.Status != "running" {
		return nil
	}
	volume := s.Modules.VolumeName("calendar-radicale", "radicale_config")
	container := s.Modules.ContainerName("calendar-radicale", "radicale")
	return radicalefs.RemoveUser(ctx, s.Docker, volume, container, username)
}

// backfillWebdavFolders waits for a freshly-installed fileshare-webdav to
// come up, then creates a folder for every LDAP user and group that
// already existed before the module was installed — see the install
// handler's comment on why this is needed at all. Best-effort and
// deliberately doesn't touch WebDAV logins/passwords: we never persist a
// user's plaintext password after their LDAP account is created, so
// there's no correct value to backfill a login with — an existing user's
// login only gets created/repaired the next time something touches their
// account (password reset, group change), same as before this existed.
func (s *Server) backfillWebdavFolders(ctx context.Context) {
	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		status, ok, err := s.Modules.GetInstalled(ctx, "fileshare-webdav")
		if err == nil && ok && status.Status == "stopped" {
			// A cold restore deliberately leaves this module offline.
			return
		}
		if err == nil && ok && status.Status == "running" {
			break
		}
		if !waitForRetry(ctx, 3*time.Second) {
			return
		}
	}

	// After a restore the directory is often still starting when we get here,
	// so keep asking until it answers (or the two minutes run out). Giving up
	// at the first refusal left every empty group folder missing.
	var usernames, groupNames []string
	for {
		dirClient, dirAvailable, err := s.directoryClient(ctx)
		if err != nil || !dirAvailable {
			return // no LDAP module, or it errored — nothing to back-fill
		}
		usernames, _, groupNames, err = webdavGroupContext(dirClient)
		if err == nil {
			break
		}
		if time.Now().After(deadline) || !waitForRetry(ctx, 3*time.Second) {
			log.Printf("webdav folder backfill: list directory: %v", err)
			return
		}
	}

	names := append([]string{"shared"}, usernames...)
	names = append(names, groupNames...)
	if err := s.ensureWebdavFolders(ctx, names...); err != nil {
		log.Printf("webdav folder backfill: %v", err)
	}
}

// rebuildWebdavRules re-applies folder-access rules for everyone without
// touching any passwords — for when group structure changes (a group is
// created/deleted, or someone moves to a different group).
func (s *Server) rebuildWebdavRules(ctx context.Context, usernames []string, groupOf map[string]string, groupNames []string) error {
	status, ok, err := s.Modules.GetInstalled(ctx, "fileshare-webdav")
	if err != nil {
		return err
	}
	if !ok || status.Status != "running" {
		return nil
	}
	volume := s.Modules.VolumeName("fileshare-webdav", "webdav_config")
	container := s.Modules.ContainerName("fileshare-webdav", "webdav")
	return webdavfs.RebuildRules(ctx, s.Docker, volume, container, usernames, groupOf, groupNames)
}

func (s *Server) removeWebdavLogin(ctx context.Context, username string) error {
	status, ok, err := s.Modules.GetInstalled(ctx, "fileshare-webdav")
	if err != nil {
		return err
	}
	if !ok || status.Status != "running" {
		return nil
	}
	volume := s.Modules.VolumeName("fileshare-webdav", "webdav_config")
	container := s.Modules.ContainerName("fileshare-webdav", "webdav")
	return webdavfs.RemoveUser(ctx, s.Docker, volume, container, username)
}

func usernamesOf(users []directory.User) []string {
	names := make([]string, len(users))
	for i, u := range users {
		names[i] = u.Username
	}
	return names
}

type ListUsersInput struct {
	SessionToken string `cookie:"itp_session"`
}

type UserOut struct {
	Username string `json:"username"`
	Email    string `json:"email"`
	Name     string `json:"name"`
	// Group is "" if the user somehow isn't in any group (shouldn't
	// happen going forward — group is required at creation — but existing
	// directories predating this feature may have ungrouped users).
	Group    string `json:"group"`
	Disabled bool   `json:"disabled"`
	// LastLogin is the last portal sign-in (RFC 3339), empty if never.
	LastLogin   string `json:"last_login,omitempty"`
	LastLoginIP string `json:"last_login_ip,omitempty"`
	// SignedIn means an unexpired portal session exists (sessions last up
	// to 7 days) — not that the person is active this minute.
	SignedIn bool `json:"signed_in"`
}

// disabledUsernames returns the set of usernames currently marked
// disabled, per our own tracking table (see migration 0003 for why this
// isn't just an LDAP attribute).
func (s *Server) disabledUsernames(ctx context.Context) (map[string]bool, error) {
	rows, err := s.DB.Query(ctx, `SELECT username FROM disabled_users`)
	if err != nil {
		return nil, fmt.Errorf("query disabled_users: %w", err)
	}
	defer rows.Close()

	disabled := make(map[string]bool)
	for rows.Next() {
		var username string
		if err := rows.Scan(&username); err != nil {
			return nil, fmt.Errorf("scan disabled_users: %w", err)
		}
		disabled[username] = true
	}
	return disabled, rows.Err()
}

// groupOf builds a username -> group name lookup from the full group
// list, for annotating each user with which group they're in.
func groupOf(groups []GroupOut) map[string]string {
	m := make(map[string]string)
	for _, g := range groups {
		for _, member := range g.Members {
			m[member] = g.Name
		}
	}
	return m
}

type ListUsersOutput struct {
	Body struct {
		// Available is false until the Identity module is installed and
		// running; the frontend shows a prompt to install it instead of
		// an empty user list.
		Available bool      `json:"available"`
		Users     []UserOut `json:"users"`
	}
}

type CreateUserInput struct {
	SessionToken string `cookie:"itp_session"`
	Body         struct {
		Username string `json:"username"`
		Email    string `json:"email"`
		Name     string `json:"name"`
		Password string `json:"password"`
		Group    string `json:"group"`
	}
}

type CreateUserOutput struct {
	Body struct {
		Success bool `json:"success"`
		// Password is what actually got set — either what was submitted,
		// or a freshly generated one if that was left blank. The admin
		// needs to see it once to hand it to the new user.
		Password string `json:"password"`
	}
}

type UsernameInput struct {
	SessionToken string `cookie:"itp_session"`
	Username     string `path:"username"`
}

type UpdateUserInput struct {
	SessionToken string `cookie:"itp_session"`
	Username     string `path:"username"`
	Body         struct {
		Email string `json:"email"`
		Name  string `json:"name"`
	}
}

type ChangeGroupInput struct {
	SessionToken string `cookie:"itp_session"`
	Username     string `path:"username"`
	Body         struct {
		Group string `json:"group"`
	}
}

type ResetPasswordInput struct {
	SessionToken string `cookie:"itp_session"`
	Username     string `path:"username"`
	Body         struct {
		Password string `json:"password"`
	}
}

type ResetPasswordOutput struct {
	Body struct {
		Success  bool   `json:"success"`
		Password string `json:"password"`
	}
}

func registerUsers(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "list-users",
		Method:      "GET",
		Path:        "/api/users",
		Summary:     "List company users (requires the Identity module)",
	}, func(ctx context.Context, in *ListUsersInput) (*ListUsersOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		client, available, err := s.directoryClient(ctx)
		if err != nil {
			return nil, internalError("check identity module", err)
		}
		out := &ListUsersOutput{}
		out.Body.Users = []UserOut{}
		out.Body.Available = available
		if !available {
			return out, nil
		}
		users, err := client.ListUsers()
		if err != nil {
			return nil, internalError("list users", err)
		}
		groups, err := client.ListGroups()
		if err != nil {
			return nil, internalError("list groups", err)
		}
		groupOut := make([]GroupOut, 0, len(groups))
		for _, g := range groups {
			groupOut = append(groupOut, GroupOut{Name: g.Name, Members: g.Members})
		}
		byUser := groupOf(groupOut)
		disabled, err := s.disabledUsernames(ctx)
		if err != nil {
			return nil, internalError("list disabled users", err)
		}
		type loginInfo struct {
			at time.Time
			ip string
		}
		logins := map[string]loginInfo{}
		if rows, err := s.DB.Query(ctx, `SELECT username, last_login_at, last_ip FROM user_logins`); err == nil {
			for rows.Next() {
				var name string
				var li loginInfo
				if rows.Scan(&name, &li.at, &li.ip) == nil {
					logins[name] = li
				}
			}
			rows.Close()
		}
		signedIn := map[string]bool{}
		if rows, err := s.DB.Query(ctx, `SELECT DISTINCT username FROM employee_sessions WHERE expires_at > now()`); err == nil {
			for rows.Next() {
				var name string
				if rows.Scan(&name) == nil {
					signedIn[name] = true
				}
			}
			rows.Close()
		}
		for _, u := range users {
			row := UserOut{
				Username: u.Username, Email: u.Email, Name: u.Name,
				Group: byUser[u.Username], Disabled: disabled[u.Username],
				SignedIn: signedIn[u.Username] && !disabled[u.Username],
			}
			if li, ok := logins[u.Username]; ok {
				row.LastLogin, row.LastLoginIP = li.at.Format(time.RFC3339), li.ip
			}
			out.Body.Users = append(out.Body.Users, row)
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "create-user",
		Method:      "POST",
		Path:        "/api/users",
		Summary:     "Create a company user",
	}, func(ctx context.Context, in *CreateUserInput) (*CreateUserOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		client, available, err := s.directoryClient(ctx)
		if err != nil {
			return nil, internalError("check identity module", err)
		}
		if !available {
			return nil, huma.Error400BadRequest("install the Identity module first")
		}
		if !validUsername.MatchString(in.Body.Username) {
			return nil, huma.Error400BadRequest("username must be 2–32 characters: lowercase letters, digits, dot, dash or underscore, starting with a letter")
		}
		if in.Body.Group == "" {
			return nil, huma.Error400BadRequest("group is required")
		}
		groups, err := client.ListGroups()
		if err != nil {
			return nil, internalError("list groups", err)
		}
		groupExists := false
		for _, g := range groups {
			if g.Name == in.Body.Group {
				groupExists = true
				break
			}
		}
		if !groupExists {
			return nil, huma.Error400BadRequest("unknown group " + in.Body.Group)
		}
		used, err := client.CreateUser(in.Body.Username, in.Body.Email, in.Body.Name, in.Body.Password)
		if err != nil {
			return nil, huma.Error400BadRequest("create user failed", err)
		}
		if err := client.AddUserToGroup(in.Body.Username, in.Body.Group); err != nil {
			return nil, internalError("user created but failed to add to group", err)
		}
		if err := s.ensureWebdavFolders(ctx, "shared", in.Body.Username); err != nil {
			log.Printf("create webdav folders for %s: %v", in.Body.Username, err)
		}
		if usernames, groupOf, groupNames, err := webdavGroupContext(client); err != nil {
			log.Printf("gather webdav group context: %v", err)
		} else if err := s.syncWebdavLogin(ctx, in.Body.Username, used, usernames, groupOf, groupNames); err != nil {
			log.Printf("sync webdav login for %s: %v", in.Body.Username, err)
		}
		if err := s.syncCalendarLogin(ctx, in.Body.Username, used); err != nil {
			log.Printf("sync calendar login for %s: %v", in.Body.Username, err)
		}
		if err := s.syncContactsLogin(ctx, in.Body.Username, used); err != nil {
			log.Printf("sync contacts login for %s: %v", in.Body.Username, err)
		}
		out := &CreateUserOutput{}
		out.Body.Success = true
		out.Body.Password = used
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "update-user",
		Method:      "PATCH",
		Path:        "/api/users/{username}",
		Summary:     "Update a company user's name/email",
	}, func(ctx context.Context, in *UpdateUserInput) (*ModuleActionOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		client, available, err := s.directoryClient(ctx)
		if err != nil {
			return nil, internalError("check identity module", err)
		}
		if !available {
			return nil, huma.Error400BadRequest("install the Identity module first")
		}
		if err := client.UpdateUser(in.Username, in.Body.Email, in.Body.Name); err != nil {
			return nil, huma.Error400BadRequest("update user failed", err)
		}
		out := &ModuleActionOutput{}
		out.Body.Success = true
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "change-user-group",
		Method:      "POST",
		Path:        "/api/users/{username}/group",
		Summary:     "Move a company user to a different group",
	}, func(ctx context.Context, in *ChangeGroupInput) (*ModuleActionOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		client, available, err := s.directoryClient(ctx)
		if err != nil {
			return nil, internalError("check identity module", err)
		}
		if !available {
			return nil, huma.Error400BadRequest("install the Identity module first")
		}
		if in.Body.Group == "" {
			return nil, huma.Error400BadRequest("group is required")
		}
		groups, err := client.ListGroups()
		if err != nil {
			return nil, internalError("list groups", err)
		}
		in.Username = strings.ToLower(in.Username)
		if !validUsername.MatchString(in.Username) {
			return nil, huma.Error400BadRequest("invalid username")
		}
		if err := moveEmployee(client, groups, in.Username, in.Body.Group); err != nil {
			if errors.Is(err, errUnknownGroup) {
				return nil, huma.Error400BadRequest("unknown group " + in.Body.Group)
			}
			return nil, internalError("could not move employee, check group membership", err)
		}
		if usernames, groupOf, groupNames, err := webdavGroupContext(client); err != nil {
			return nil, internalError("group changed but could not read file permissions", err)
		} else if err := s.rebuildWebdavRules(ctx, usernames, groupOf, groupNames); err != nil {
			return nil, internalError("group changed but file permissions could not be updated", err)
		}
		out := &ModuleActionOutput{}
		out.Body.Success = true
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "reset-user-password",
		Method:      "POST",
		Path:        "/api/users/{username}/reset-password",
		Summary:     "Reset a company user's password",
	}, func(ctx context.Context, in *ResetPasswordInput) (*ResetPasswordOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		in.Username = strings.ToLower(in.Username)
		if !validUsername.MatchString(in.Username) {
			return nil, huma.Error400BadRequest("invalid username")
		}
		client, available, err := s.directoryClient(ctx)
		if err != nil {
			return nil, internalError("check identity module", err)
		}
		if !available {
			return nil, huma.Error400BadRequest("install the Identity module first")
		}
		var disabled bool
		if err := s.DB.QueryRow(ctx, `SELECT EXISTS(SELECT FROM disabled_users WHERE lower(username)=$1)`, in.Username).Scan(&disabled); err != nil {
			return nil, internalError("check account status", err)
		}
		if disabled {
			return nil, huma.Error400BadRequest("enable the account before resetting its password")
		}
		used, err := client.ResetPassword(in.Username, in.Body.Password)
		if err != nil {
			return nil, huma.Error400BadRequest("reset password failed", err)
		}
		revokeErr := s.Employee.RevokeAll(ctx, in.Username)
		if usernames, groupOf, groupNames, err := webdavGroupContext(client); err != nil {
			log.Printf("gather webdav group context: %v", err)
		} else if err := s.syncWebdavLogin(ctx, in.Username, used, usernames, groupOf, groupNames); err != nil {
			log.Printf("sync webdav login for %s: %v", in.Username, err)
		}
		if err := s.syncCalendarLogin(ctx, in.Username, used); err != nil {
			log.Printf("sync calendar login for %s: %v", in.Username, err)
		}
		if err := s.syncContactsLogin(ctx, in.Username, used); err != nil {
			log.Printf("sync contacts login for %s: %v", in.Username, err)
		}
		if revokeErr != nil {
			return nil, internalError("password reset but session revocation failed", revokeErr)
		}
		out := &ResetPasswordOutput{}
		out.Body.Success = true
		out.Body.Password = used
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "delete-user",
		Method:      "DELETE",
		Path:        "/api/users/{username}",
		Summary:     "Delete a company user",
	}, func(ctx context.Context, in *UsernameInput) (*ModuleActionOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		in.Username = strings.ToLower(in.Username)
		if !validUsername.MatchString(in.Username) {
			return nil, huma.Error400BadRequest("invalid username")
		}
		client, available, err := s.directoryClient(ctx)
		if err != nil {
			return nil, internalError("check identity module", err)
		}
		if !available {
			return nil, huma.Error400BadRequest("install the Identity module first")
		}
		if nb, ok, err := s.netbirdClient(ctx); err == nil && ok {
			if err := s.revokeVpnAccess(ctx, nb, in.Username); err != nil {
				log.Printf("revoke vpn access for deleted user %s: %v", in.Username, err)
			}
		}
		s.lockPhone(ctx, in.Username, true)
		if _, err := s.DB.Exec(ctx, `DELETE FROM user_logins WHERE username = $1`, in.Username); err != nil {
			log.Printf("forget sign-ins of deleted user %s: %v", in.Username, err)
		}
		_ = s.forgetLanguage(ctx, employeeLanguage, in.Username) // logs its own failure
		// OpenLDAP doesn't automatically clean up a group's `member`
		// reference when the member entry is deleted (verified: refint is
		// loaded but not configured for this attribute) — do it ourselves
		// first, before the user (and thus the ability to identify their
		// DN) is gone.
		if groups, err := client.ListGroups(); err != nil {
			log.Printf("list groups before deleting %s: %v", in.Username, err)
		} else {
			for _, g := range groups {
				for _, member := range g.Members {
					if member == in.Username {
						if err := client.RemoveUserFromGroup(in.Username, g.Name); err != nil {
							log.Printf("remove %s from group %s: %v", in.Username, g.Name, err)
						}
					}
				}
			}
		}
		if err := client.DeleteUser(in.Username); err != nil {
			return nil, huma.Error400BadRequest("delete user failed", err)
		}
		revokeErr := s.Employee.RevokeAll(ctx, in.Username)
		if err := s.removeWebdavLogin(ctx, in.Username); err != nil {
			log.Printf("remove webdav login for %s: %v", in.Username, err)
		}
		if err := s.removeCalendarLogin(ctx, in.Username); err != nil {
			log.Printf("remove calendar login for %s: %v", in.Username, err)
		}
		if err := s.removeContactsLogin(ctx, in.Username); err != nil {
			log.Printf("remove contacts login for %s: %v", in.Username, err)
		}
		if revokeErr != nil {
			return nil, internalError("revoke employee sessions", revokeErr)
		}
		if _, err := s.DB.Exec(ctx, `DELETE FROM disabled_users WHERE lower(username) = $1`, in.Username); err != nil {
			log.Printf("clear disabled flag for deleted user %s: %v", in.Username, err)
		}
		out := &ModuleActionOutput{}
		out.Body.Success = true
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "disable-user",
		Method:      "POST",
		Path:        "/api/users/{username}/disable",
		Summary:     "Disable a company user without deleting their account",
	}, func(ctx context.Context, in *UsernameInput) (*ModuleActionOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		in.Username = strings.ToLower(in.Username)
		if !validUsername.MatchString(in.Username) {
			return nil, huma.Error400BadRequest("invalid username")
		}
		client, available, err := s.directoryClient(ctx)
		if err != nil {
			return nil, internalError("check identity module", err)
		}
		if !available {
			return nil, huma.Error400BadRequest("install the Identity module first")
		}
		// Revoke their ability to authenticate by resetting their LDAP
		// password to a value nobody is shown, and dropping their WebDAV
		// login — their account, group membership, and files are untouched.
		if _, err := client.ResetPassword(in.Username, ""); err != nil {
			return nil, huma.Error400BadRequest("disable user failed", err)
		}
		revokeErr := s.Employee.Disable(ctx, in.Username)
		if err := s.removeWebdavLogin(ctx, in.Username); err != nil {
			log.Printf("remove webdav login for disabled user %s: %v", in.Username, err)
		}
		if err := s.removeCalendarLogin(ctx, in.Username); err != nil {
			log.Printf("remove calendar login for disabled user %s: %v", in.Username, err)
		}
		if err := s.removeContactsLogin(ctx, in.Username); err != nil {
			log.Printf("remove contacts login for disabled user %s: %v", in.Username, err)
		}
		if nb, ok, err := s.netbirdClient(ctx); err == nil && ok {
			if err := s.revokeVpnAccess(ctx, nb, in.Username); err != nil {
				log.Printf("revoke vpn access for disabled user %s: %v", in.Username, err)
			}
		}
		s.lockPhone(ctx, in.Username, false)
		if revokeErr != nil {
			return nil, internalError("record disabled account and revoke sessions", revokeErr)
		}
		out := &ModuleActionOutput{}
		out.Body.Success = true
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "enable-user",
		Method:      "POST",
		Path:        "/api/users/{username}/enable",
		Summary:     "Re-enable a disabled company user with a fresh password",
	}, func(ctx context.Context, in *UsernameInput) (*ResetPasswordOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		in.Username = strings.ToLower(in.Username)
		if !validUsername.MatchString(in.Username) {
			return nil, huma.Error400BadRequest("invalid username")
		}
		client, available, err := s.directoryClient(ctx)
		if err != nil {
			return nil, internalError("check identity module", err)
		}
		if !available {
			return nil, huma.Error400BadRequest("install the Identity module first")
		}
		// We never stored their old password (disabling reset it to
		// something nobody was shown), so re-enabling means issuing a
		// fresh one rather than restoring the old.
		used, err := client.ResetPassword(in.Username, "")
		if err != nil {
			return nil, huma.Error400BadRequest("enable user failed", err)
		}
		revokeErr := s.Employee.RevokeAll(ctx, in.Username)
		if usernames, groupOf, groupNames, err := webdavGroupContext(client); err != nil {
			log.Printf("gather webdav group context: %v", err)
		} else if err := s.syncWebdavLogin(ctx, in.Username, used, usernames, groupOf, groupNames); err != nil {
			log.Printf("sync webdav login for re-enabled user %s: %v", in.Username, err)
		}
		if err := s.syncCalendarLogin(ctx, in.Username, used); err != nil {
			log.Printf("sync calendar login for re-enabled user %s: %v", in.Username, err)
		}
		if err := s.syncContactsLogin(ctx, in.Username, used); err != nil {
			log.Printf("sync contacts login for re-enabled user %s: %v", in.Username, err)
		}
		if revokeErr != nil {
			return nil, internalError("revoke employee sessions", revokeErr)
		}
		if _, err := s.DB.Exec(ctx, `DELETE FROM disabled_users WHERE lower(username) = $1`, in.Username); err != nil {
			return nil, internalError("clear disabled state", err)
		}
		out := &ResetPasswordOutput{}
		out.Body.Success = true
		out.Body.Password = used
		return out, nil
	})
}

// lockPhone cuts off a person's desk phone or softphone: their extension's
// password is replaced with one nobody knows, so the phone can no longer
// sign in. On delete the extension is also let go of (it stays as a shared
// phone, with its voicemail, for the admin to reassign). The phone module
// reads this table itself and applies the change within seconds; if it isn't
// installed there is nothing to do.
func (s *Server) lockPhone(ctx context.Context, username string, release bool) {
	var installed bool
	if err := s.DB.QueryRow(ctx, `SELECT to_regclass('voip_extensions') IS NOT NULL`).Scan(&installed); err != nil || !installed {
		return
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		log.Printf("lock phone for %s: %v", username, err)
		return
	}
	q := `UPDATE voip_extensions SET password = $2 WHERE username = $1`
	if release {
		q = `UPDATE voip_extensions SET password = $2, username = NULL WHERE username = $1`
	}
	if _, err := s.DB.Exec(ctx, q, username, hex.EncodeToString(b)); err != nil {
		log.Printf("lock phone for %s: %v", username, err)
	}
}

type membershipEditor interface {
	AddUserToGroup(username, group string) error
	RemoveUserFromGroup(username, group string) error
}

var errUnknownGroup = errors.New("unknown group")

// Validate before editing. LDAP updates separate group entries individually,
// so put any removed memberships back if the move fails.
func moveEmployee(client membershipEditor, groups []directory.Group, username, target string) error {
	found, alreadyMember := false, false
	var old []string
	for _, g := range groups {
		if g.Name == target {
			found = true
		}
		for _, member := range g.Members {
			if member == username {
				if g.Name == target {
					alreadyMember = true
				} else {
					old = append(old, g.Name)
				}
				break
			}
		}
	}
	if !found {
		return errUnknownGroup
	}
	var removed []string
	rollback := func(cause error) error {
		for _, group := range removed {
			if err := client.AddUserToGroup(username, group); err != nil {
				cause = errors.Join(cause, fmt.Errorf("restore membership in %s: %w", group, err))
			}
		}
		return cause
	}
	for _, group := range old {
		if err := client.RemoveUserFromGroup(username, group); err != nil {
			return rollback(err)
		}
		removed = append(removed, group)
	}
	if !alreadyMember {
		if err := client.AddUserToGroup(username, target); err != nil {
			return rollback(err)
		}
	}
	return nil
}
