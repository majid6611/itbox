package app

import "testing"

func TestSentenceOverAPageBreak(t *testing.T) {
	got := blocksOf([]string{
		"15. Termination\nThe Client may end it at once if the Supplier misses the agreed response time three\n\n",
		"times in one month.\n\n16. Liability\n\nThe Supplier shall take care.",
	}, true)
	want := "15. Termination The Client may end it at once if the Supplier misses the agreed response time three times in one month."
	if len(got) != 2 || got[0].Text != want || got[0].Page != 1 || got[1].Page != 2 {
		t.Errorf("got %+v", got)
	}
	// A new sentence or a heading is left alone.
	if got := blocksOf([]string{"Terms", "The fee is due."}, true); len(got) != 2 {
		t.Errorf("joined: %+v", got)
	}
}
