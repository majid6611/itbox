package main

import (
	"testing"
	"time"
)

type fakeProc struct{ stopped bool }

func (f *fakeProc) Stop() { f.stopped = true }

type rig struct {
	t     *testing.T
	r     *relay
	now   time.Time
	procs map[string]*fakeProc
	runs  int
}

func newRig(t *testing.T) *rig {
	g := &rig{t: t, now: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC), procs: map[string]*fakeProc{}}
	g.r = newRelay(func(tn tunnel) (proc, error) {
		g.runs++
		p := &fakeProc{}
		g.procs[tn.User] = p
		return p, nil
	}, func() time.Time { return g.now })
	return g
}

func (g *rig) tun(user string, port int, mins int) tunnel {
	return tunnel{User: user, Secret: "s-" + user, Port: port, ExpiresAt: g.now.Add(time.Duration(mins) * time.Minute).Format(timeFmt)}
}

func (g *rig) live() int { return len(g.r.running) }

func TestOpensAndClosesWithTheList(t *testing.T) {
	g := newRig(t)
	a := g.tun("s1", 20001, 120)
	g.r.reconcile([]tunnel{a}, true)
	if g.live() != 1 || g.runs != 1 {
		t.Fatalf("live %d runs %d", g.live(), g.runs)
	}
	g.r.reconcile([]tunnel{a}, true) // unchanged: nothing restarts
	if g.runs != 1 {
		t.Errorf("restarted a healthy tunnel: %d starts", g.runs)
	}
	g.r.reconcile([]tunnel{}, true) // the receiver ended the session
	if g.live() != 0 || !g.procs["s1"].stopped {
		t.Error("an ended session's tunnel is still up")
	}
}

func TestExpiryIsEnforcedWithoutTheReceiver(t *testing.T) {
	g := newRig(t)
	a := g.tun("s1", 20001, 30)
	g.r.reconcile([]tunnel{a}, true)
	g.now = g.now.Add(10 * time.Minute)
	g.r.reconcile(nil, false) // receiver down: the tunnel keeps going
	if g.live() != 1 {
		t.Error("a receiver outage cut a live session short")
	}
	g.now = g.now.Add(21 * time.Minute)
	g.r.reconcile(nil, false) // still down, but the time is up
	if g.live() != 0 || !g.procs["s1"].stopped {
		t.Error("a session stayed open past its expiry while the receiver was down")
	}
}

func TestNothingStartsWhileUnreachableOrExpired(t *testing.T) {
	g := newRig(t)
	g.r.reconcile([]tunnel{g.tun("s1", 20001, 30)}, false)
	if g.live() != 0 {
		t.Error("started a tunnel without a fresh answer")
	}
	g.r.reconcile([]tunnel{g.tun("s2", 20002, -5)}, true)
	if g.live() != 0 {
		t.Error("started a tunnel that is already past its time")
	}
	bad := g.tun("s3", 20003, 30)
	bad.ExpiresAt = "garbage"
	g.r.reconcile([]tunnel{bad}, true)
	if g.live() != 0 {
		t.Error("started a tunnel with an unreadable expiry")
	}
}

func TestChangedLoginReplacesTheTunnel(t *testing.T) {
	g := newRig(t)
	a := g.tun("s1", 20001, 60)
	g.r.reconcile([]tunnel{a}, true)
	first := g.procs["s1"]
	a.Secret = "different"
	g.r.reconcile([]tunnel{a}, true) // old one stops, new one starts next round
	g.r.reconcile([]tunnel{a}, true)
	if !first.stopped || g.live() != 1 || g.runs != 2 {
		t.Errorf("stopped=%v live=%d runs=%d", first.stopped, g.live(), g.runs)
	}
}

func TestStopAll(t *testing.T) {
	g := newRig(t)
	g.r.reconcile([]tunnel{g.tun("s1", 20001, 60), g.tun("s2", 20002, 60)}, true)
	g.r.stopAll()
	if g.live() != 0 || !g.procs["s1"].stopped || !g.procs["s2"].stopped {
		t.Error("stopAll left tunnels up")
	}
}
