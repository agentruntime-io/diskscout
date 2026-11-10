package main

// When to quit because the window is gone. The window's own process ending already quits the app; this is the second check, for a
// window the app cannot watch: one opened in a browser that was already running, or in the default browser.

import (
	"fmt"
	"time"
)

type idleGuard struct {
	hub         *Hub
	limit       time.Duration
	started     time.Time
	windowAlive func() bool // the app window's own process is still running
	lastWall    time.Time   // the wall clock at the previous check
}

// check runs about once a second and says why the app should quit, or "" to keep going.
//
// Two things must not count as "the window is gone". While the window's own process runs, a missing live connection is not the
// window closing (the process ending is the signal for that): the connection drops when the computer goes to sleep, and the app
// used to quit seconds later with the window still open. And after the computer wakes, the window has not had a chance to
// reconnect yet, so the time it was away says nothing: the count starts again.
func (g *idleGuard) check(now time.Time) string {
	wall := now.Round(0) // without the monotonic reading, which may stand still while the computer sleeps
	if !g.lastWall.IsZero() && wall.Sub(g.lastWall) > 3*time.Second {
		g.hub.forgetIdle()
	}
	g.lastWall = wall
	if g.windowAlive != nil && g.windowAlive() {
		return ""
	}
	if d, ok := g.hub.idleFor(); ok && d > g.limit {
		return fmt.Sprintf("no window for %s, quitting", d.Round(time.Second))
	} else if !ok && !g.hub.wasConnected() && now.Sub(g.started) > 2*time.Minute {
		return "no window ever connected, quitting"
	}
	return ""
}
