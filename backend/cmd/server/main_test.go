package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestShutdown(t *testing.T) {
	for _, force := range []bool{false, true} {
		name := "drain"
		if force {
			name = "deadline"
		}
		t.Run(name, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			entered, release, ended := make(chan struct{}), make(chan struct{}), make(chan struct{})
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(ended)
				close(entered)
				select {
				case <-release:
					io.WriteString(w, "complete")
				case <-r.Context().Done():
				}
			})
			grace := 3 * time.Second
			if force {
				grace = 50 * time.Millisecond
			}
			result := make(chan error, 1)
			go func() { result <- serve(ctx, ln, handler, grace) }()
			body := make(chan string, 1)
			go func() {
				client := &http.Client{Timeout: 5 * time.Second}
				resp, err := client.Get("http://" + ln.Addr().String())
				if err != nil {
					body <- ""
					return
				}
				defer resp.Body.Close()
				b, _ := io.ReadAll(resp.Body)
				body <- string(b)
			}()
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("no request")
			}
			cancel()
			if !force {
				// Wait until shutdown has closed the listener before completing the request.
				for deadline := time.Now().Add(time.Second); ; {
					conn, err := net.DialTimeout("tcp", ln.Addr().String(), 100*time.Millisecond)
					if err != nil {
						break
					}
					conn.Close()
					if time.Now().After(deadline) {
						t.Fatal("listener stayed open")
					}
					time.Sleep(time.Millisecond)
				}
				close(release)
			}
			err = <-result
			if force && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("expected deadline, got %v", err)
			}
			if !force && err != nil {
				t.Fatal(err)
			}
			if out := <-body; !force && out != "complete" {
				t.Fatalf("response interrupted: %q", out)
			}
			select {
			case <-ended:
			case <-time.After(time.Second):
				t.Fatal("handler did not exit")
			}
		})
	}
}
