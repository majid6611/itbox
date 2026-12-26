package api

import "testing"

func TestMemberOfSeveralChannels(t *testing.T) {
	mine := []string{"partners", "payroll"}
	for channel, want := range map[string]bool{"partners": true, "payroll": true, "accounting": false, "": false} {
		if memberOf(mine, channel) != want {
			t.Errorf("memberOf(%v, %q) = %v", mine, channel, !want)
		}
	}
}
