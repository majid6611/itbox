package directory

import (
	"slices"
	"testing"

	"github.com/go-ldap/ldap/v3"
)

func TestGroupsInListsEveryGroupOfTheUser(t *testing.T) {
	group := func(cn string, members ...string) *ldap.Entry {
		return ldap.NewEntry("cn="+cn, map[string][]string{"cn": {cn}, "member": members})
	}
	entries := []*ldap.Entry{group("partners", "uid=nadia"), group("sales", "uid=bob"), group("payroll", "uid=bob", "uid=nadia")}
	if got := groupsIn(entries, "uid=nadia"); !slices.Equal(got, []string{"partners", "payroll"}) {
		t.Errorf("groups = %v", got)
	}
	if got := groupsIn(entries, "uid=nobody"); len(got) != 0 {
		t.Errorf("groups = %v", got)
	}
}
