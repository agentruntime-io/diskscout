package main

import (
	"strings"
	"testing"
	"time"
)

// a hub whose window was connected and left `ago` ago
func hubWindowLeft(ago time.Duration) *Hub {
	h := newHub()
	h.unsubscribe(h.subscribe())
	h.mu.Lock()
	h.emptySince = time.Now().Add(-ago)
	h.mu.Unlock()
	return h
}

func TestIdleGuardQuitsWhenAWindowItCannotWatchIsGone(t *testing.T) {
	g := &idleGuard{hub: hubWindowLeft(30 * time.Second), limit: 8 * time.Second, started: time.Now().Add(-time.Hour), windowAlive: func() bool { return false }}
	if why := g.check(time.Now()); !strings.HasPrefix(why, "no window for") {
		t.Fatalf("a window that left 30 s ago, with no process to watch, should quit: %q", why)
	}
}

func TestIdleGuardNeverQuitsWhileTheWindowProcessRuns(t *testing.T) {
	// the connection drops when the computer sleeps; the window is still there, and its process ending is what closes the app
	g := &idleGuard{hub: hubWindowLeft(10 * time.Minute), limit: 8 * time.Second, started: time.Now().Add(-time.Hour), windowAlive: func() bool { return true }}
	if why := g.check(time.Now()); why != "" {
		t.Fatalf("no connection is not a closed window while its process runs: %q", why)
	}
}

func TestIdleGuardKeepsRunningWhileAWindowIsConnected(t *testing.T) {
	h := newHub()
	h.subscribe()
	g := &idleGuard{hub: h, limit: time.Millisecond, started: time.Now().Add(-time.Hour)}
	if why := g.check(time.Now()); why != "" {
		t.Fatalf("a connected window is there: %q", why)
	}
}

func TestIdleGuardGivesTheWindowTimeToComeBackAfterSleep(t *testing.T) {
	g := &idleGuard{hub: hubWindowLeft(30 * time.Second), limit: 80 * time.Millisecond, started: time.Now().Add(-time.Hour), windowAlive: func() bool { return false }}
	now := time.Now()
	g.lastWall = now.Add(-6 * time.Hour) // the previous check was before the computer went to sleep
	if why := g.check(now); why != "" {
		t.Fatalf("right after waking the window has not had a chance to reconnect: %q", why)
	}
	time.Sleep(150 * time.Millisecond)
	if why := g.check(time.Now()); !strings.HasPrefix(why, "no window for") {
		t.Fatalf("a window that stays away after waking should still end the app, got %q", why)
	}
}

func TestIdleGuardOrdinaryTicksDoNotRestartTheCount(t *testing.T) {
	g := &idleGuard{hub: hubWindowLeft(30 * time.Second), limit: 8 * time.Second, started: time.Now().Add(-time.Hour), windowAlive: func() bool { return false }}
	now := time.Now()
	g.lastWall = now.Add(-time.Second)
	if why := g.check(now); why == "" {
		t.Fatal("a normal one-second tick must not look like sleep")
	}
}

func TestIdleGuardGivesUpOnAWindowThatNeverConnected(t *testing.T) {
	soon := &idleGuard{hub: newHub(), limit: 8 * time.Second, started: time.Now().Add(-30 * time.Second), windowAlive: func() bool { return false }}
	if why := soon.check(time.Now()); why != "" {
		t.Fatalf("give a starting window time: %q", why)
	}
	late := &idleGuard{hub: newHub(), limit: 8 * time.Second, started: time.Now().Add(-3 * time.Minute), windowAlive: func() bool { return false }}
	if why := late.check(time.Now()); why != "no window ever connected, quitting" {
		t.Fatalf("got %q", why)
	}
}
