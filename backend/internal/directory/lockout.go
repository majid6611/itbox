package directory

import (
	"fmt"
	"strconv"

	"github.com/go-ldap/ldap/v3"
)

// The directory image comes with a rule of its own: an account is locked for
// five minutes after 3 wrong passwords, and a failure is only forgotten at the
// next successful login. That lets anyone who knows a username keep its owner
// out, and catches people who simply mistype.
const (
	lockoutAttempts    = 10
	lockoutForgetAfter = 300 // seconds; as long as the image's lockout lasts
)

// EnsureLockoutPolicy raises the number of wrong passwords that lock an account
// and lets old failures expire. A rule that is already more lenient, or a
// directory without one, is left alone.
func (c *Client) EnsureLockoutPolicy() error {
	conn, err := c.connect()
	if err != nil {
		return err
	}
	defer conn.Close()

	dn := "cn=DefaultPasswordPolicy,ou=Policies," + c.baseDN
	res, err := conn.Search(ldap.NewSearchRequest(dn, ldap.ScopeBaseObject, ldap.NeverDerefAliases, 1, 5, false,
		"(objectClass=pwdPolicy)", []string{"pwdMaxFailure", "pwdFailureCountInterval"}, nil))
	if ldap.IsErrorWithCode(err, ldap.LDAPResultNoSuchObject) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read lockout rule: %w", err)
	}
	if len(res.Entries) == 0 {
		return nil
	}

	number := func(name string) int {
		n, _ := strconv.Atoi(res.Entries[0].GetAttributeValue(name))
		return n
	}
	req := ldap.NewModifyRequest(dn, nil)
	// 0 means "no limit" for the first and "never forget" for the second.
	if n := number("pwdMaxFailure"); n > 0 && n < lockoutAttempts {
		req.Replace("pwdMaxFailure", []string{strconv.Itoa(lockoutAttempts)})
	}
	if number("pwdFailureCountInterval") == 0 {
		req.Replace("pwdFailureCountInterval", []string{strconv.Itoa(lockoutForgetAfter)})
	}
	if len(req.Changes) == 0 {
		return nil
	}
	if err := conn.Modify(req); err != nil {
		return fmt.Errorf("change lockout rule: %w", err)
	}
	return nil
}
