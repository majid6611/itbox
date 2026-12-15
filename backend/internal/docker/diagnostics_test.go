package docker

import (
	"strings"
	"testing"
)

func TestBoundedDiagnostics(t *testing.T) {
	var b diagnosticTail
	for _, s := range []string{"begin", strings.Repeat("x", diagnosticLimit*4), strings.Repeat("y", diagnosticLimit-1), "last error"} {
		n, err := b.Write([]byte(s))
		if err != nil || n != len(s) || len(b.data) > diagnosticLimit {
			t.Fatalf("write=%d retained=%d err=%v", n, len(b.data), err)
		}
	}
	if !strings.HasSuffix(b.String(), "last error") {
		t.Fatal("lost final diagnostic")
	}
}
