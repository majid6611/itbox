package api

import "testing"

func TestPrivateMAC(t *testing.T) {
	for mac, want := range map[string]bool{
		"00:11:22:33:44:55": false,
		"aa:bb:cc:dd:ee:01": true, // a = 1010, bit 0x02 set
		"a4:83:e7:00:00:01": false,
		"02:00:00:00:00:01": true,
		"f6:00:00:00:00:01": true,
		"":                  false,
	} {
		if got := PrivateMAC(mac); got != want {
			t.Errorf("PrivateMAC(%q) = %v, want %v", mac, got, want)
		}
	}
}
