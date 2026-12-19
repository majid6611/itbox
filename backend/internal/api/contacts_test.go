package api

import "testing"

func TestContactIDsRoundTripAnyFileName(t *testing.T) {
	for _, name := range []string{"abc-1", "odd name", "a%41 b", "ünï.vcf", "x@y"} {
		got, ok := decodeContactID(encodeContactID(name))
		if !ok || got != name {
			t.Errorf("%q came back as %q (ok=%v)", name, got, ok)
		}
	}
	for _, bad := range []string{"", "!!!", encodeContactID(".."), encodeContactID("../x"), encodeContactID("a/b")} {
		if _, ok := decodeContactID(bad); ok {
			t.Errorf("%q should be refused", bad)
		}
	}
}
