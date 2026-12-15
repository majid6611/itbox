package docker

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReceiverFailureStopsProducer(t *testing.T) {
	bin := t.TempDir()
	// A large producer fills the OS pipe if a failed reader leaves it open.
	const script = `#!/bin/sh
case "$1" in
source) while :; do printf '%4096s' x || exit 1; done ;;
sink) echo "destination full" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	err := NewClient().pipe(ctx, []string{"source"}, []string{"sink"})
	if ctx.Err() != nil || err == nil || !strings.Contains(err.Error(), "destination full") {
		t.Fatalf("receiver failure should stop producer immediately: %v (%v)", err, ctx.Err())
	}
}

func TestTransferPipe(t *testing.T) {
	bin := t.TempDir()
	const script = `#!/bin/sh
case "$1" in
send) echo fixture ;;
fail) echo fixture; echo "source interrupted" >&2; exit 1 ;;
receive) read -r data && test "$data" = fixture ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := NewClient().pipe(ctx, []string{"send"}, []string{"receive"}); err != nil {
		t.Fatal(err)
	}
	err := NewClient().pipe(ctx, []string{"fail"}, []string{"receive"})
	if err == nil || !strings.Contains(err.Error(), "source interrupted") {
		t.Fatalf("lost producer error: %v", err)
	}
}
