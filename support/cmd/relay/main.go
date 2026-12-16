// Command relay is the vendor side of support access. It asks the receiver
// which support sessions are live and runs one chisel server per session, so
// a session's tunnel exists exactly as long as the session does: when the
// receiver ends it (or its time is up) the process is killed and the tunnel
// and its port go with it.
//
// nginx forwards /tunnel/<port> on the receiver's hostname to the chisel server
// for that port (see README). Tunnel ports are only reachable on the relay
// host's loopback, never from the internet.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

const (
	pollEvery = 5 * time.Second
	// A chisel server for tunnel port N listens on N+ListenOffset.
	listenOffset = 10000
	timeFmt      = "2006-01-02T15:04:05Z"
)

type tunnel struct {
	User      string `json:"user"`
	Secret    string `json:"secret"`
	Port      int    `json:"port"`
	ExpiresAt string `json:"expires_at"`
}

func (t tunnel) expiry() time.Time {
	e, err := time.Parse(timeFmt, t.ExpiresAt)
	if err != nil {
		return time.Time{} // unreadable: treated as already over
	}
	return e
}

// proc is one running chisel server.
type proc interface{ Stop() }

// starter starts a chisel server for a tunnel. Swapped in tests.
type starter func(t tunnel) (proc, error)

type relay struct {
	start starter
	now   func() time.Time

	mu      sync.Mutex
	running map[string]running // by tunnel user
}

type running struct {
	t   tunnel
	p   proc
	end time.Time
}

func newRelay(start starter, now func() time.Time) *relay {
	return &relay{start: start, now: now, running: map[string]running{}}
}

// reconcile makes what runs match want. A nil want means the receiver could
// not be reached: nothing new starts and nothing is stopped early, but a
// session's own expiry is still enforced, so a receiver outage can neither
// cut a live session short nor keep one open past its time.
func (r *relay) reconcile(want []tunnel, reachable bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	for user, run := range r.running {
		wanted := false
		for _, w := range want {
			if w.User == user && w.Secret == run.t.Secret && w.Port == run.t.Port {
				wanted = true
			}
		}
		if !now.Before(run.end) || (reachable && !wanted) {
			run.p.Stop()
			delete(r.running, user)
			log.Printf("closed tunnel %s (port %d)", user, run.t.Port)
		}
	}
	if !reachable {
		return
	}
	for _, w := range want {
		end := w.expiry()
		if _, ok := r.running[w.User]; ok || !now.Before(end) {
			continue
		}
		p, err := r.start(w)
		if err != nil {
			log.Printf("could not open tunnel %s: %v", w.User, err)
			continue
		}
		r.running[w.User] = running{t: w, p: p, end: end}
		log.Printf("opened tunnel %s (port %d) until %s", w.User, w.Port, w.ExpiresAt)
	}
}

func (r *relay) stopAll() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for u, run := range r.running {
		run.p.Stop()
		delete(r.running, u)
	}
}

// ---- real chisel ----

type chiselProc struct {
	cmd      *exec.Cmd
	authFile string
	done     chan struct{}
}

func (c *chiselProc) Stop() {
	_ = c.cmd.Process.Kill()
	<-c.done
	_ = os.Remove(c.authFile)
}

// chisel starts `chisel server` for one tunnel. The login is allowed to open
// exactly one reverse port, its own, and nothing else.
func chisel(bin, dir string) starter {
	return func(t tunnel) (proc, error) {
		if t.Port < 1024 || t.Port+listenOffset > 65535 || t.User == "" || t.Secret == "" {
			return nil, fmt.Errorf("refusing odd tunnel %+v", t.User)
		}
		auth, _ := json.Marshal(map[string][]string{t.User + ":" + t.Secret: {fmt.Sprintf("^R:0.0.0.0:%d$", t.Port)}})
		f := filepath.Join(dir, fmt.Sprintf("auth-%d.json", t.Port))
		if err := os.WriteFile(f, auth, 0o600); err != nil {
			return nil, err
		}
		cmd := exec.Command(bin, "server", "--reverse", "--host", "0.0.0.0",
			"--port", fmt.Sprint(t.Port+listenOffset), "--authfile", f)
		cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
		if err := cmd.Start(); err != nil {
			os.Remove(f)
			return nil, err
		}
		p := &chiselProc{cmd: cmd, authFile: f, done: make(chan struct{})}
		go func() { _ = cmd.Wait(); close(p.done) }()
		return p, nil
	}
}

func fetch(ctx context.Context, url, token string) ([]tunnel, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/relay/api/tunnels", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("receiver answered %s", resp.Status)
	}
	var out []tunnel
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

func main() {
	token := os.Getenv("RELAY_TOKEN")
	url := os.Getenv("RECEIVER_URL")
	if url == "" {
		url = "http://itbox-support:8095"
	}
	if len(token) < 20 {
		log.Fatal("RELAY_TOKEN must be set (20+ characters) and match the receiver's")
	}
	bin := os.Getenv("CHISEL_BIN")
	if bin == "" {
		bin = "/usr/local/bin/chisel"
	}
	dir, err := os.MkdirTemp("", "relay")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	r := newRelay(chisel(bin, dir), time.Now)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	log.Printf("relay up, polling %s every %s", url, pollEvery)
	for {
		want, err := fetch(ctx, url, token)
		if err != nil {
			log.Printf("receiver: %v (keeping live tunnels until they expire)", err)
		}
		r.reconcile(want, err == nil)
		select {
		case <-ctx.Done():
			r.stopAll()
			return
		case <-time.After(pollEvery):
		}
	}
}
