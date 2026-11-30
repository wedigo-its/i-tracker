// setupui_test.go
// The setup box without a window: bar, texts in both languages, layout and pixels
// Version: 2026.11.30

package setupui

// The bar never runs backwards and never lies about a step being done, each
// text exists in both languages and fits its box at every scale, and the blue
// of the bar really is where the progress says. With -setupui-png <dir> the
// test writes the frames as PNG files, for looking at them.

import (
	"flag"
	"fmt"
	"i-tracker/internal/i18n"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var pngDir = flag.String("setupui-png", "", "write the frames as PNG files to `DIR`")

func TestBarNeverRunsBackwards(t *testing.T) {
	now := time.Unix(1000, 0)
	b := newBar(now)
	last := 0.0
	step := func(to float64, d time.Duration) {
		b.begin(now, to)
		for end := now.Add(d); now.Before(end); now = now.Add(16 * time.Millisecond) {
			got := b.tick(now)
			if got < last {
				t.Fatalf("the bar went back from %v to %v", last, got)
			}
			if got > b.to+1e-9 {
				t.Fatalf("the bar is at %v, past the end of its step %v", got, b.to)
			}
			last = got
		}
	}
	step(0.05, time.Second)
	step(0.4, 200*time.Millisecond)
	step(0.2, time.Second) // a smaller end must not pull it back
	step(0.6, 30*time.Second)
	b.complete(now)
	for i := 0; i < 1000 && !b.done(); i++ {
		now = now.Add(16 * time.Millisecond)
		b.tick(now)
	}
	if !b.done() {
		t.Fatalf("the bar stopped at %v after complete", b.shown)
	}
}

func TestBarWaitsAtTheEndOfAStep(t *testing.T) {
	now := time.Unix(1000, 0)
	b := newBar(now)
	b.begin(now, 0.5)
	for range 60 * 60 * 10 { // ten minutes at 60 frames
		now = now.Add(16 * time.Millisecond)
		b.tick(now)
	}
	if b.shown > 0.5 || b.shown < 0.49 {
		t.Fatalf("a step that does not end should hold just below its end 0.5, shown %v", b.shown)
	}
	if b.done() {
		t.Fatal("a running step reported the bar as done")
	}
}

func TestBarHasATopSpeed(t *testing.T) {
	now := time.Unix(1000, 0)
	b := newBar(now)
	b.complete(now)
	now = now.Add(barFullTime / 2)
	if got := b.tick(now); got > 0.51 {
		t.Fatalf("half the full time should cover at most half the bar, got %v", got)
	}
}

func TestStateAfterFailure(t *testing.T) {
	now := time.Unix(1000, 0)
	st := newState(now)
	st.fail(TextFailedBack)
	st.begin(now, TextCopying, 0.5)
	st.finish(now, TextDone)
	v, closeNow := st.advance(now.Add(time.Hour), 1, "de")
	if !v.failed || v.status != TextFailedBack || closeNow {
		t.Fatalf("a failed box must stay failed and open, got %+v, close %v", v, closeNow)
	}
	if !st.closable() {
		t.Fatal("a failed box must be closable")
	}
}

func TestFinishHoldsTheFullBarThenCloses(t *testing.T) {
	now := time.Unix(1000, 0)
	st := newState(now)
	if st.closable() {
		t.Fatal("a running box must not be closable")
	}
	st.finish(now, TextDone)
	closedAt := time.Time{}
	var doneAt time.Time
	for i := 0; i < 1000 && closedAt.IsZero(); i++ {
		now = now.Add(16 * time.Millisecond)
		v, closeNow := st.advance(now, 1, "de")
		if v.progress >= 1 && doneAt.IsZero() {
			doneAt = now
		}
		if closeNow {
			closedAt = now
		}
	}
	if closedAt.IsZero() || closedAt.Sub(doneAt) < finishHold {
		t.Fatalf("full at %v, closed at %v, want at least %v in between", doneAt, closedAt, finishHold)
	}
}

// Every text exists in German and in English, and the two differ.
func TestTextsComplete(t *testing.T) {
	keys := []Text{TextChecking, TextCopying, TextStopping, TextClosing, TextReplacing, TextConfiguring, TextStarting,
		TextFinishing, TextDone, TextUpdated, TextRepaired, TextNewer, TextRemoving, TextRemoved, TextFailedKept,
		TextFailedBack, TextFailedBroken, TextFailedFresh, TextFailedRemove, TextFailedBusy, textClose, textOpenLog}
	if len(keys) != len(texts) {
		t.Fatalf("%d keys listed, %d texts: list every new key here", len(keys), len(texts))
	}
	for _, k := range keys {
		de, en := k.in(i18n.DE), k.in(i18n.EN)
		if de == "" || en == "" || de == string(k) || en == string(k) {
			t.Errorf("%q: de %q, en %q", k, de, en)
		}
		if de == en {
			t.Errorf("%q is not translated: %q", k, de)
		}
	}
}

func TestLangOf(t *testing.T) {
	for in, want := range map[string]string{"de-DE": "de", "de-AT": "de", "DE": "de", "en-US": "en", "fr-FR": "en", "": "en"} {
		if got := LangOf(in); got != want {
			t.Errorf("LangOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func testArt(t *testing.T) *art {
	t.Helper()
	a, err := newArt()
	if err != nil {
		t.Fatal(err)
	}
	return a
}

var langs = []string{i18n.DE, i18n.EN}

func failure(k Text) bool {
	switch k {
	case TextFailedKept, TextFailedBack, TextFailedBroken, TextFailedFresh, TextFailedRemove, TextFailedBusy:
		return true
	}
	return false
}

// A running box keeps one line, or the window would jump between steps. Failures may wrap.
func TestRunningTextsFitOneLine(t *testing.T) {
	a := testArt(t)
	for _, lang := range langs {
		for k := range texts {
			if failure(k) {
				continue
			}
			for _, scale := range []float64{1, 1.25, 1.5, 2, 3} {
				if n := len(a.lines(view{scale: scale, lang: lang, status: k})); n != 1 {
					t.Errorf("%s %q wraps to %d lines at scale %v", lang, k, n, scale)
				}
			}
		}
	}
}

// The running box is 480 x 240 logical pixels, with the large centred logo of the GoDesk setup (2026-11-30,
// from 2026-11-11 until then 180 with the small logo on the left).
func TestBoxSize(t *testing.T) {
	a := testArt(t)
	if w, h := a.size(view{scale: 1, lang: "de", status: TextCopying}); w != 480 || h != 240 {
		t.Fatalf("box %dx%d, want 480x240", w, h)
	}
}

// Everything stays inside the frame: the text and the buttons, at each scale and language.
func TestFailedBoxLayout(t *testing.T) {
	a := testArt(t)
	for _, lang := range langs {
		for k := range texts {
			if !failure(k) {
				continue
			}
			for _, scale := range []float64{1, 1.5, 2} {
				v := view{scale: scale, lang: lang, status: k, failed: true}
				w, h := a.size(v)
				bounds := image.Rect(0, 0, w, h)
				buttons := a.buttons(v)
				if len(buttons) != 2 {
					t.Fatalf("%d buttons", len(buttons))
				}
				for _, b := range buttons {
					if !b.rect.In(bounds) {
						t.Errorf("%s %s at %v: button %v outside %v", lang, k, scale, b.rect, bounds)
					}
				}
				if buttons[1].rect.Overlaps(buttons[0].rect) {
					t.Errorf("the buttons overlap: %v, %v", buttons[0].rect, buttons[1].rect)
				}
				textEnd := px(float64(textTop+len(a.lines(v))*textLine), scale)
				if textEnd > buttons[0].rect.Min.Y {
					t.Errorf("%s %s at %v: the text ends at %d, the buttons start at %d", lang, k, scale, textEnd, buttons[0].rect.Min.Y)
				}
			}
		}
	}
}

// isBar is the blue of the bar, also under the sheen, and not the red of a failure.
func isBar(c color.RGBA) bool {
	r, g, b := int(c.R), int(c.G), int(c.B)
	return b > r+60 && b > g+20
}

// The blue part of the bar ends where the progress says, and a failed bar has no blue.
func TestBarPixels(t *testing.T) {
	a := testArt(t)
	row := px(barY+barH/2, 2)
	x0, x1 := px(boxPad, 2), px(boxWidth-boxPad, 2)
	for _, p := range []float64{0.1, 0.25, 0.5, 0.75, 1} {
		img := a.frame(view{scale: 2, lang: "de", status: TextCopying, progress: p, sheen: 0.5})
		last := x0
		for x := x0; x < x1; x++ {
			if isBar(img.RGBAAt(x, row)) {
				last = x + 1
			}
		}
		want := x0 + int(p*float64(x1-x0))
		if diff := last - want; diff < -4 || diff > 4 {
			t.Errorf("progress %v: blue ends at %d, want about %d", p, last, want)
		}
	}
	img := a.frame(view{scale: 2, lang: "de", status: TextFailedBack, failed: true, progress: 0.5})
	for x := x0; x < x1; x++ {
		if c := img.RGBAAt(x, row); isBar(c) {
			t.Fatalf("a failed bar has blue at %d: %v", x, c)
		}
	}
}

// The status line really draws, umlauts included, with the system font and with the embedded one.
func TestTextLeavesInk(t *testing.T) {
	for _, embedded := range []bool{false, true} {
		a := testArt(t)
		if embedded {
			a.sys = nil
		}
		v := view{scale: 1, lang: "de", status: TextClosing}
		withText := a.frame(v)
		w, _ := a.size(v)
		ink := 0
		for y := textTop; y < textTop+textLine; y++ {
			for x := boxPad; x < w-boxPad; x++ {
				if withText.RGBAAt(x, y) != colCard {
					ink++
				}
			}
		}
		if ink < 200 {
			t.Fatalf("embedded font %v: the status line left only %d pixels of ink", embedded, ink)
		}
	}
}

// The logo stands centred: symbol and wordmark together, without the symbol's
// faint shadow, which falls on one side only.
func TestLogoIsCentred(t *testing.T) {
	a := testArt(t)
	img := a.frame(view{scale: 2, lang: "de", status: TextCopying})
	w := img.Rect.Dx()
	left, right := w, 0
	for y := px(logoTop, 2); y < px(logoTop+squareSize, 2); y++ { // below the corner with the wedigo logo
		for x := range w {
			if c := img.RGBAAt(x, y); int(c.R)+int(c.G)+int(c.B) < 3*215 {
				left, right = min(left, x), max(right, x)
			}
		}
	}
	if diff := left - (w - 1 - right); diff < -8 || diff > 8 {
		t.Fatalf("logo from %d to %d in a width of %d: %d off centre", left, right, w, diff/2)
	}
}

// The base frame is reused only while nothing static has changed.
func TestBaseFollowsTheStatus(t *testing.T) {
	a := testArt(t)
	first := a.frame(view{scale: 1, lang: "de", status: TextCopying})
	other := a.frame(view{scale: 1, lang: "de", status: TextStarting})
	if string(first.Pix) == string(other.Pix) {
		t.Fatal("a new status did not change the frame")
	}
	moved := a.frame(view{scale: 1, lang: "de", status: TextStarting, progress: 0.5})
	if string(moved.Pix) == string(other.Pix) {
		t.Fatal("progress did not change the frame")
	}
}

func TestWritePNG(t *testing.T) {
	if *pngDir == "" {
		t.Skip("no -setupui-png")
	}
	a := testArt(t)
	write := func(name string, v view) {
		f, err := os.Create(filepath.Join(*pngDir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, a.frame(v)); err != nil {
			t.Fatal(err)
		}
	}
	for _, lang := range langs {
		write("running-"+lang, view{scale: 1, lang: lang, status: TextCopying, progress: 0.42, sheen: 0.6})
		write("failed-"+lang, view{scale: 1, lang: lang, status: TextFailedBack, failed: true, progress: 0.7})
		write("done-"+lang, view{scale: 1, lang: lang, status: TextDone, progress: 1})
		write("console-"+lang, view{scale: 1, lang: lang, status: TextClosing, progress: 0.5, sheen: 0.3})
		write("removed-"+lang, view{scale: 1, lang: lang, status: TextRemoved, progress: 1})
	}
	for _, s := range []float64{1.5, 2} {
		write(fmt.Sprintf("running-de-%v", s), view{scale: s, lang: "de", status: TextStarting, progress: 0.8, sheen: 0.3})
		write(fmt.Sprintf("failed-en-%v", s), view{scale: s, lang: "en", status: TextFailedFresh, failed: true, progress: 0.7})
	}
}
