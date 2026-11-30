// bar.go
// How the progress bar of the setup box moves
// Version: 2026.11.30

package setupui

// Real progress comes in steps of very unequal length: unpacking takes under a
// second, a service start can take a minute, and no step can say how far along
// it is. So the bar crawls towards the end of the running step, slowing down and
// never reaching it, and only a finished step lets it past. It never runs
// backwards, and it has a top speed, so a fast installation still reads as
// progress instead of a flash. Time comes in as a parameter, which keeps all of
// this testable without a window. Taken from the GoDesk setup.

import (
	"math"
	"time"
)

const (
	barCrawl    = 2 * time.Second        // a running step has covered 63 % of its share after this long
	barSmooth   = 120 * time.Millisecond // how softly the shown value follows the target
	barFullTime = 1200 * time.Millisecond
)

// bar is not safe for concurrent use; Box guards it.
type bar struct {
	from, to float64
	started  time.Time
	shown    float64
	last     time.Time
}

func newBar(now time.Time) *bar { return &bar{started: now, last: now} }

// begin ends the running step and starts the one that ends at to. A value at or below
// the running step's end changes nothing: the bar does not go back.
func (b *bar) begin(now time.Time, to float64) {
	to = min(to, 1)
	if to <= b.to {
		return
	}
	b.from, b.to, b.started = b.to, to, now
}

// complete lets the bar run to its end.
func (b *bar) complete(now time.Time) {
	b.from, b.to, b.started = 1, 1, now
}

// tick returns the value to show at now.
func (b *bar) tick(now time.Time) float64 {
	dt := now.Sub(b.last)
	if dt <= 0 {
		return b.shown
	}
	b.last = now
	crawl := 1 - math.Exp(-float64(now.Sub(b.started))/float64(barCrawl))
	target := b.from + (b.to-b.from)*crawl
	next := b.shown + (target-b.shown)*(1-math.Exp(-float64(dt)/float64(barSmooth)))
	next = min(next, b.shown+float64(dt)/float64(barFullTime))
	if b.to == 1 && b.from == 1 && next > 0.999 {
		next = 1
	}
	b.shown = max(b.shown, next)
	return b.shown
}

// done says the bar has reached its end.
func (b *bar) done() bool { return b.shown >= 1 }
