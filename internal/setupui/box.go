// box.go
// The setup box as the installer sees it: tell it the step, it shows the step and moves the bar
// Version: 2026.11.30

// Package setupui is the window of the Windows setup and the uninstall: a
// plain box with the i-Tracker logo, a progress bar and one status line,
// drawn in pure Go into an RGBA buffer (render.go) and shown by a Win32 popup
// (box_windows.go). Taken from the GoDesk setup, with i-Tracker's logo and
// colours. Begin, Finish and Fail are safe from any goroutine, so the
// installation can run its steps in a straight line while the window lives on
// its own locked thread.
package setupui

import (
	"errors"
	"sync"
	"time"
)

// ErrUnsupported: the box exists on Windows only.
var ErrUnsupported = errors.New("setupui: only on Windows")

const (
	frameEvery = 16 * time.Millisecond
	sheenEvery = 1600 * time.Millisecond
	// finishHold is how long the full bar stays before the box closes, so the
	// end can be seen; a sentence that says something new gets time to be read.
	finishHold = 1500 * time.Millisecond
	newerHold  = 3 * time.Second
)

// Deps wires a box.
type Deps struct {
	Lang      string           // "de" or "en"; empty: from the user's locale
	Now       func() time.Time // optional: time.Now
	OnOpenLog func()           // the button "Open log" of a failed box; optional
}

// state is what the window thread reads for each frame.
type state struct {
	mu       sync.Mutex
	bar      *bar
	status   Text
	failed   bool
	finished bool
	doneAt   time.Time // when the bar reached its end after Finish
	started  time.Time
}

func newState(now time.Time) *state {
	return &state{bar: newBar(now), status: TextChecking, started: now}
}

func (st *state) begin(now time.Time, t Text, to float64) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.failed || st.finished {
		return
	}
	st.status = t
	st.bar.begin(now, to)
}

func (st *state) finish(now time.Time, t Text) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.failed {
		return
	}
	st.status, st.finished = t, true
	st.bar.complete(now)
}

func (st *state) fail(t Text) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.status, st.failed, st.finished = t, true, false
}

// advance returns the frame at now and whether the box should close by itself.
func (st *state) advance(now time.Time, scale float64, lang string) (view, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	v := view{scale: scale, lang: lang, status: st.status, failed: st.failed}
	v.progress = st.bar.tick(now)
	v.sheen = float64(now.Sub(st.started)%sheenEvery) / float64(sheenEvery)
	if !st.finished || !st.bar.done() {
		return v, false
	}
	if st.doneAt.IsZero() {
		st.doneAt = now
	}
	hold := finishHold
	if st.status == TextNewer {
		hold = newerHold
	}
	return v, now.Sub(st.doneAt) >= hold
}

func (st *state) closable() bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.failed
}
