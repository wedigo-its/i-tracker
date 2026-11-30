//go:build windows

// box_windows.go
// The window of the setup box: a Win32 popup that shows the frames of render.go

package setupui

// WS_POPUP without a title bar, in the taskbar so it can be found again, centred
// on the monitor under the pointer, and it can be dragged by any spot that is no
// button. Square on purpose: Windows 11 would round the corners, so
// DWMWA_WINDOW_CORNER_PREFERENCE says not to. System DLLs only and only through
// NewLazySystemDLL: this runs elevated out of the downloads folder, where a
// planted DLL would otherwise get loaded. There is nothing to click while it
// installs: an installation half done is the one thing the box must not offer,
// so closing works only once it has failed. Taken from the GoDesk setup.

import (
	"fmt"
	"image"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	gdi32  = windows.NewLazySystemDLL("gdi32.dll")
	shcore = windows.NewLazySystemDLL("shcore.dll")
	dwmapi = windows.NewLazySystemDLL("dwmapi.dll")
	kernel = windows.NewLazySystemDLL("kernel32.dll")

	pRegisterClassEx     = user32.NewProc("RegisterClassExW")
	pCreateWindowEx      = user32.NewProc("CreateWindowExW")
	pDefWindowProc       = user32.NewProc("DefWindowProcW")
	pDestroyWindow       = user32.NewProc("DestroyWindow")
	pShowWindow          = user32.NewProc("ShowWindow")
	pSetForeground       = user32.NewProc("SetForegroundWindow")
	pSetWindowPos        = user32.NewProc("SetWindowPos")
	pGetMessage          = user32.NewProc("GetMessageW")
	pTranslateMessage    = user32.NewProc("TranslateMessage")
	pDispatchMessage     = user32.NewProc("DispatchMessageW")
	pPostQuitMessage     = user32.NewProc("PostQuitMessage")
	pPostMessage         = user32.NewProc("PostMessageW")
	pSetTimer            = user32.NewProc("SetTimer")
	pInvalidateRect      = user32.NewProc("InvalidateRect")
	pBeginPaint          = user32.NewProc("BeginPaint")
	pEndPaint            = user32.NewProc("EndPaint")
	pLoadCursor          = user32.NewProc("LoadCursorW")
	pLoadIcon            = user32.NewProc("LoadIconW")
	pGetCursorPos        = user32.NewProc("GetCursorPos")
	pScreenToClient      = user32.NewProc("ScreenToClient")
	pMonitorFromPoint    = user32.NewProc("MonitorFromPoint")
	pGetMonitorInfo      = user32.NewProc("GetMonitorInfoW")
	pSetDpiContext       = user32.NewProc("SetProcessDpiAwarenessContext")
	pSetDIBitsToDevice   = gdi32.NewProc("SetDIBitsToDevice")
	pGetDpiForMonitor    = shcore.NewProc("GetDpiForMonitor")
	pDwmSetWindowAttr    = dwmapi.NewProc("DwmSetWindowAttribute")
	pGetUserDefaultLocal = kernel.NewProc("GetUserDefaultLocaleName")
	pGetModuleHandle     = kernel.NewProc("GetModuleHandleW")
)

const (
	wsPopup       = 0x80000000
	wsExAppwindow = 0x00040000
	csDropshadow  = 0x00020000

	wmDestroy    = 0x0002
	wmPaint      = 0x000F
	wmClose      = 0x0010
	wmErasebkgnd = 0x0014
	wmNchittest  = 0x0084
	wmKeydown    = 0x0100
	wmTimer      = 0x0113
	wmLbuttonup  = 0x0202
	wmDpichanged = 0x02E0
	wmApp        = 0x8000
	wmAppFit     = wmApp + 1 // the frame size changed: fit the window, on its own thread

	htClient  = 1
	htCaption = 2

	vkReturn = 0x0D
	vkEscape = 0x1B

	swShow        = 5
	swpNomove     = 0x0002
	swpNozorder   = 0x0004
	swpNoactivate = 0x0010
	idcArrow      = 32512
	timerFrame    = 1

	monitorDefaultToNearest = 2
	dpiPerMonitorV2         = ^uintptr(3) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2, -4
	dwmaCornerPreference    = 33
	dwmcpDoNotRound         = 1
)

type (
	wndclassex struct {
		size                uint32
		style               uint32
		proc                uintptr
		clsExtra, wndExtra  int32
		instance, icon      uintptr
		cursor, background  uintptr
		menuName, className *uint16
		iconSmall           uintptr
	}
	point struct{ x, y int32 }
	rect  struct{ left, top, right, bottom int32 }
	msg   struct {
		hwnd    uintptr
		message uint32
		wParam  uintptr
		lParam  uintptr
		time    uint32
		pt      point
		private uint32
	}
	paintstruct struct {
		hdc       uintptr
		erase     int32
		paint     rect
		restore   int32
		incUpdate int32
		reserved  [32]byte
	}
	monitorinfo struct {
		size          uint32
		monitor, work rect
		flags         uint32
	}
	bitmapinfoheader struct {
		size                       uint32
		width, height              int32
		planes, bitCount           uint16
		compression, sizeImage     uint32
		xPelsPerMeter, yPelsPerMtr int32
		clrUsed, clrImportant      uint32
	}
)

// Box is the open setup box.
type Box struct {
	d    Deps
	st   *state
	art  *art
	lang string
	done chan struct{}

	// Touched on the window thread only.
	hwnd  uintptr
	scale float64
	last  view
	bgra  []byte
	size  image.Point // the size the window was last given
}

var (
	current     *Box
	currentMu   sync.Mutex
	boxProcP    = windows.NewCallback(boxProc)
	boxClass    sync.Once
	boxClassErr error
)

const boxClassName = "i-TrackerSetupBox"

// Open shows the box.
func Open(d Deps) (*Box, error) {
	if d.Lang == "" {
		d.Lang = LangOf(userLocale())
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	a, err := newArt()
	if err != nil {
		return nil, err
	}
	b := &Box{d: d, st: newState(d.Now()), art: a, lang: d.Lang, done: make(chan struct{})}
	ready := make(chan error, 1)
	go b.loop(ready)
	if err := <-ready; err != nil {
		return nil, err
	}
	return b, nil
}

// Begin shows t and starts the step that ends at the fraction to of the bar.
func (b *Box) Begin(t Text, to float64) { b.st.begin(b.d.Now(), t, to) }

// Finish runs the bar to its end, shows t and closes the box shortly after.
func (b *Box) Finish(t Text) { b.st.finish(b.d.Now(), t) }

// Fail turns the bar red and shows t with the buttons; the box stays until it is closed.
func (b *Box) Fail(t Text) {
	b.st.fail(t)
	pPostMessage.Call(b.hwnd, wmAppFit, 0, 0)
}

// Wait returns once the box has closed.
func (b *Box) Wait() { <-b.done }

func userLocale() string {
	var buf [85]uint16 // LOCALE_NAME_MAX_LENGTH
	if n, _, _ := pGetUserDefaultLocal.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); n == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:])
}

func registerBoxClass() error {
	boxClass.Do(func() {
		name, _ := windows.UTF16PtrFromString(boxClassName)
		cursor, _, _ := pLoadCursor.Call(0, idcArrow)
		module, _, _ := pGetModuleHandle.Call(0)
		appIcon, _ := windows.UTF16PtrFromString("APP") // the resource name of winres.json
		icon, _, _ := pLoadIcon.Call(module, uintptr(unsafe.Pointer(appIcon)))
		wc := wndclassex{style: csDropshadow, proc: boxProcP, className: name, cursor: cursor, instance: module, icon: icon}
		wc.size = uint32(unsafe.Sizeof(wc))
		if r, _, err := pRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
			boxClassErr = fmt.Errorf("RegisterClassEx: %w", err)
		}
	})
	return boxClassErr
}

func (b *Box) loop(ready chan<- error) {
	runtime.LockOSThread()
	defer close(b.done)
	pSetDpiContext.Call(dpiPerMonitorV2) // refused when the manifest said so already: that is fine
	if err := registerBoxClass(); err != nil {
		ready <- err
		return
	}
	name, _ := windows.UTF16PtrFromString(boxClassName)
	title, _ := windows.UTF16PtrFromString("i-Tracker Setup")
	hwnd, _, err := pCreateWindowEx.Call(wsExAppwindow, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(title)),
		wsPopup, 0, 0, 1, 1, 0, 0, 0, 0)
	if hwnd == 0 {
		ready <- fmt.Errorf("CreateWindowEx: %w", err)
		return
	}
	b.hwnd = hwnd
	currentMu.Lock()
	current = b
	currentMu.Unlock()

	corner := uint32(dwmcpDoNotRound)
	pDwmSetWindowAttr.Call(hwnd, dwmaCornerPreference, uintptr(unsafe.Pointer(&corner)), unsafe.Sizeof(corner)) // not on Windows 10: its corners are square anyway
	b.place()
	pShowWindow.Call(hwnd, swShow)
	pSetForeground.Call(hwnd)
	pSetTimer.Call(hwnd, timerFrame, uintptr(frameEvery/time.Millisecond), 0)
	ready <- nil

	var m msg
	for {
		r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
	currentMu.Lock()
	current = nil
	currentMu.Unlock()
}

// place centres the box on the monitor under the pointer, at that monitor's scale.
func (b *Box) place() {
	var p point
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	mon, _, _ := pMonitorFromPoint.Call(uintptr(*(*uint64)(unsafe.Pointer(&p))), monitorDefaultToNearest)
	var dpiX, dpiY uint32
	b.scale = 1
	if r, _, _ := pGetDpiForMonitor.Call(mon, 0, uintptr(unsafe.Pointer(&dpiX)), uintptr(unsafe.Pointer(&dpiY))); r == 0 && dpiX > 0 {
		b.scale = float64(dpiX) / 96
	}
	mi := monitorinfo{}
	mi.size = uint32(unsafe.Sizeof(mi))
	pGetMonitorInfo.Call(mon, uintptr(unsafe.Pointer(&mi)))
	v, _ := b.st.advance(b.d.Now(), b.scale, b.lang)
	w, h := b.art.size(v)
	b.size = image.Pt(w, h)
	x := mi.work.left + (mi.work.right-mi.work.left-int32(w))/2
	y := mi.work.top + (mi.work.bottom-mi.work.top-int32(h))/2
	pSetWindowPos.Call(b.hwnd, 0, uintptr(x), uintptr(y), uintptr(w), uintptr(h), swpNozorder|swpNoactivate)
}

// fit gives the window the size of this frame, where it stands. What the frame does not cover
// nobody paints, so a window bigger than its frame would keep showing what stood there before,
// the buttons of an answered question for one (2026-11-06). Every frame comes by here, so no
// change of the text has to remember it.
func (b *Box) fit(v view) {
	w, h := b.art.size(v)
	if b.size == image.Pt(w, h) {
		return
	}
	b.size = image.Pt(w, h)
	pSetWindowPos.Call(b.hwnd, 0, 0, 0, uintptr(w), uintptr(h), swpNozorder|swpNoactivate|swpNomove)
}

func boxProc(hwnd uintptr, m uint32, wp, lp uintptr) uintptr {
	currentMu.Lock()
	b := current
	currentMu.Unlock()
	if b != nil && b.hwnd == hwnd {
		if r, handled := b.handle(m, wp, lp); handled {
			return r
		}
	}
	r, _, _ := pDefWindowProc.Call(hwnd, uintptr(m), wp, lp)
	return r
}

func (b *Box) handle(m uint32, wp, lp uintptr) (uintptr, bool) {
	switch m {
	case wmTimer:
		v, closeNow := b.st.advance(b.d.Now(), b.scale, b.lang)
		b.last = v
		if closeNow {
			pDestroyWindow.Call(b.hwnd)
			return 0, true
		}
		b.fit(v)
		pInvalidateRect.Call(b.hwnd, 0, 0)
		return 0, true
	case wmPaint:
		b.paint()
		return 0, true
	case wmErasebkgnd:
		return 1, true
	case wmClose:
		if b.st.closable() {
			pDestroyWindow.Call(b.hwnd)
		}
		return 0, true // while it installs, there is nothing to close
	case wmDestroy:
		pPostQuitMessage.Call(0)
		return 0, true
	case wmKeydown:
		if (wp == vkReturn || wp == vkEscape) && b.st.closable() {
			pDestroyWindow.Call(b.hwnd)
		}
		return 0, true
	case wmAppFit:
		b.place()
		return 0, true
	case wmDpichanged: // dragged to a monitor with another scale: stay where Windows suggests
		b.scale = float64(wp&0xFFFF) / 96
		v, _ := b.st.advance(b.d.Now(), b.scale, b.lang)
		w, h := b.art.size(v)
		b.size = image.Pt(w, h)
		r := *(**rect)(unsafe.Pointer(&lp)) // lParam points at the suggested rectangle
		pSetWindowPos.Call(b.hwnd, 0, uintptr(r.left), uintptr(r.top), uintptr(w), uintptr(h), swpNozorder|swpNoactivate)
		return 0, true
	case wmNchittest:
		p := point{int32(int16(lp & 0xFFFF)), int32(int16((lp >> 16) & 0xFFFF))}
		pScreenToClient.Call(b.hwnd, uintptr(unsafe.Pointer(&p)))
		if b.buttonAt(p) != "" {
			return htClient, true
		}
		return htCaption, true
	case wmLbuttonup:
		switch b.buttonAt(point{int32(int16(lp & 0xFFFF)), int32(int16((lp >> 16) & 0xFFFF))}) {
		case textClose:
			pDestroyWindow.Call(b.hwnd)
		case textOpenLog:
			if b.d.OnOpenLog != nil {
				go b.d.OnOpenLog()
			}
		}
		return 0, true
	}
	return 0, false
}

func (b *Box) buttonAt(p point) Text {
	for _, btn := range b.art.buttons(b.last) {
		if image.Pt(int(p.x), int(p.y)).In(btn.rect) {
			return btn.text
		}
	}
	return ""
}

func (b *Box) paint() {
	var ps paintstruct
	hdc, _, _ := pBeginPaint.Call(b.hwnd, uintptr(unsafe.Pointer(&ps)))
	defer pEndPaint.Call(b.hwnd, uintptr(unsafe.Pointer(&ps)))
	if b.last.scale == 0 {
		b.last, _ = b.st.advance(b.d.Now(), b.scale, b.lang)
	}
	img := b.art.frame(b.last)
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if len(b.bgra) != len(img.Pix) {
		b.bgra = make([]byte, len(img.Pix))
	}
	for i := 0; i+3 < len(img.Pix); i += 4 {
		b.bgra[i], b.bgra[i+1], b.bgra[i+2], b.bgra[i+3] = img.Pix[i+2], img.Pix[i+1], img.Pix[i], 0xFF
	}
	bi := bitmapinfoheader{width: int32(w), height: -int32(h), planes: 1, bitCount: 32} // negative: top-down
	bi.size = uint32(unsafe.Sizeof(bi))
	pSetDIBitsToDevice.Call(hdc, 0, 0, uintptr(w), uintptr(h), 0, 0, 0, uintptr(h),
		uintptr(unsafe.Pointer(&b.bgra[0])), uintptr(unsafe.Pointer(&bi)), 0)
}
