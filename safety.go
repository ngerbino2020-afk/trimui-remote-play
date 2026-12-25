package main

import (
	"sync"
	"time"
)

// The UI owns presentation. The transport checks freshness independently in
// case SDL blocks. A generation change invalidates work already in the decoder.
const frameTimeout = 350 * time.Millisecond

type safety struct {
	mu                     sync.Mutex
	generation             uint64
	enabled, paused, armed bool
	shown, waiting         time.Time
	input                  pad
}

func (p *pipeline) resetLocked(now time.Time) {
	g := &p.guard
	g.generation++
	g.shown = time.Time{}
	g.waiting = now
	g.input = pad{}
	g.armed = false
	p.picture.Store(nil)
	p.rumble.Store(nil)
	p.needKey.Store(true)
}
func (p *pipeline) videoState(enabled bool, now time.Time) {
	g := &p.guard
	g.mu.Lock()
	defer g.mu.Unlock()
	g.enabled = enabled
	p.resetLocked(now)
}
func (p *pipeline) lockState(locked bool, now time.Time) {
	g := &p.guard
	g.mu.Lock()
	defer g.mu.Unlock()
	if p.locked.Swap(locked) != locked {
		p.resetLocked(now)
	}
}
func (p *pipeline) pause(paused, interrupted bool, now time.Time) {
	g := &p.guard
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.paused != paused || interrupted {
		g.paused = paused
		p.resetLocked(now)
	}
}
func (p *pipeline) current() (uint64, bool) {
	g := &p.guard
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.generation, g.enabled && !g.paused && !p.locked.Load()
}
func (p *pipeline) activeLocked(now time.Time) bool {
	g := &p.guard
	if !g.shown.IsZero() && now.Sub(g.shown) > frameTimeout {
		p.resetLocked(now)
	}
	return g.enabled && !g.paused && !p.locked.Load() && !g.shown.IsZero()
}
func (p *pipeline) presented(f *frame, now time.Time) bool {
	g := &p.guard
	g.mu.Lock()
	defer g.mu.Unlock()
	p.activeLocked(now)
	if f.generation != g.generation || !g.enabled || g.paused || p.locked.Load() || now.Sub(f.created) > frameTimeout {
		return false
	}
	g.shown = now
	return true
}
func neutral(v pad) bool {
	if v.buttons != 0 {
		return false
	}
	for _, n := range v.axes {
		if n > 8192 || n < -8192 {
			return false
		}
	}
	return true
}
func (p *pipeline) sample(v pad, now time.Time) bool {
	g := &p.guard
	g.mu.Lock()
	defer g.mu.Unlock()
	if !p.activeLocked(now) {
		return false
	}
	if !g.armed {
		g.armed = neutral(v)
		g.input = pad{}
	} else {
		g.input = v
	}
	return true
}
func (p *pipeline) freshPicture(now time.Time) bool {
	g := &p.guard
	g.mu.Lock()
	defer g.mu.Unlock()
	return p.activeLocked(now)
}
func (p *pipeline) controls(now time.Time) (pad, bool) {
	g := &p.guard
	g.mu.Lock()
	defer g.mu.Unlock()
	if !p.activeLocked(now) || !g.armed {
		return pad{}, false
	}
	return g.input, true
}
func (p *pipeline) timedOut(now time.Time) bool {
	g := &p.guard
	g.mu.Lock()
	defer g.mu.Unlock()
	return !p.activeLocked(now) && p.connected.Load() && !p.locked.Load() && !g.paused && !g.waiting.IsZero() && now.Sub(g.waiting) > 15*time.Second
}

// Delay the first chord button briefly so a two-button exit stays local.
// Release a quick single tap for one poll. Ignore all controls until release
// after an exit gesture, even if the gesture was cancelled.
type escapeGesture struct {
	pending         uint16
	since           time.Time
	passed, blocked bool
}

func (e *escapeGesture) filter(v pad, raw uint32, now time.Time) (pad, bool) {
	keys := v.buttons & chord
	emergency := countPhysical(raw) >= 4
	if keys == chord || emergency {
		e.blocked = true
		e.pending = 0
		return pad{}, true
	}
	if e.blocked {
		if raw == 0 && neutral(v) {
			*e = escapeGesture{}
		}
		return pad{}, false
	}
	if keys == 0 {
		if !e.passed {
			v.buttons |= e.pending
		}
		*e = escapeGesture{}
		return v, false
	}
	if e.pending != keys {
		*e = escapeGesture{pending: keys, since: now}
	}
	if now.Sub(e.since) >= 120*time.Millisecond {
		e.passed = true
	} else {
		v.buttons &^= chord
	}
	return v, false
}
