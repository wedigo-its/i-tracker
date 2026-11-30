//go:build windows

// box_windows_test.go
// The keys and buttons of the box, through the message handler the window uses, without a window

package setupui

import (
	"testing"
	"time"
)

func testBox(t *testing.T) *Box {
	t.Helper()
	return &Box{d: Deps{Now: time.Now}, st: newState(time.Now()), art: testArt(t), lang: "de", scale: 1}
}

// While it installs nothing closes the box: not the close message, not Escape.
func TestRunningBoxDoesNotClose(t *testing.T) {
	b := testBox(t)
	for _, m := range []struct {
		msg uint32
		wp  uintptr
	}{{wmClose, 0}, {wmKeydown, vkEscape}, {wmKeydown, vkReturn}} {
		if _, handled := b.handle(m.msg, m.wp, 0); !handled {
			t.Fatalf("message %#x not handled", m.msg)
		}
		if b.st.closable() {
			t.Fatal("a running box became closable")
		}
	}
}

// A failed box has its two buttons where the handler looks for them.
func TestFailedBoxButtons(t *testing.T) {
	b := testBox(t)
	opened := make(chan struct{}, 1)
	b.d.OnOpenLog = func() { opened <- struct{}{} }
	b.st.fail(TextFailedKept)
	b.last, _ = b.st.advance(time.Now(), 1, "de")
	buttons := b.art.buttons(b.last)
	if len(buttons) != 2 {
		t.Fatalf("buttons %+v", buttons)
	}
	for _, btn := range buttons {
		mid := btn.rect.Min.Add(btn.rect.Size().Div(2))
		if got := b.buttonAt(point{int32(mid.X), int32(mid.Y)}); got != btn.text {
			t.Fatalf("at %v: %q, want %q", mid, got, btn.text)
		}
	}
	for _, btn := range buttons {
		if btn.text == textOpenLog {
			mid := btn.rect.Min.Add(btn.rect.Size().Div(2))
			b.handle(wmLbuttonup, 0, uintptr(mid.X)|uintptr(mid.Y)<<16)
		}
	}
	select {
	case <-opened:
	case <-time.After(5 * time.Second):
		t.Fatal("Open log did nothing")
	}
}
