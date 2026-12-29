package zone

import (
	"testing"
	"time"
)

func TestTheServersZoneUntilOneIsChosen(t *testing.T) {
	t.Cleanup(func() { Set("") })
	if Location() != time.Local {
		t.Fatal("default must be the server's zone")
	}
	if err := Set("Asia/Tokyo"); err != nil {
		t.Fatal(err)
	}
	if Location().String() != "Asia/Tokyo" {
		t.Fatalf("got %s", Location())
	}
	if err := Set(""); err != nil || Location() != time.Local {
		t.Fatal("empty must go back to the server's zone")
	}
}

func TestOnlyRealZoneNamesAreAccepted(t *testing.T) {
	t.Cleanup(func() { Set("") })
	for _, bad := range []string{"Local", "Mars/Olympus", "../etc/passwd", "UTC\nX=1", " "} {
		if Set(bad) == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
