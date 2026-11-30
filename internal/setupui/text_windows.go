//go:build windows

// text_windows.go
// The words of the box, drawn by Windows with Segoe UI and ClearType

package setupui

// The embedded font, rasterised in shades of grey without hinting, came out soft
// at 13 px in the GoDesk setup. GDI hints the font to the pixel grid and uses
// ClearType, and Segoe UI is made for this size and is on every supported
// Windows. A device context is made for each call and nothing is kept: the box
// draws its text rarely, and the art is created on one thread and used on another.

import (
	"image"
	"image/color"
	"math"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	pCreateCompatibleDC   = gdi32.NewProc("CreateCompatibleDC")
	pDeleteDC             = gdi32.NewProc("DeleteDC")
	pCreateDIBSection     = gdi32.NewProc("CreateDIBSection")
	pSelectObject         = gdi32.NewProc("SelectObject")
	pDeleteObject         = gdi32.NewProc("DeleteObject")
	pCreateFont           = gdi32.NewProc("CreateFontW")
	pSetBkMode            = gdi32.NewProc("SetBkMode")
	pSetTextColor         = gdi32.NewProc("SetTextColor")
	pSetTextAlign         = gdi32.NewProc("SetTextAlign")
	pTextOut              = gdi32.NewProc("TextOutW")
	pGetTextExtentPoint32 = gdi32.NewProc("GetTextExtentPoint32W")
	pGdiFlush             = gdi32.NewProc("GdiFlush")
)

const (
	systemFontName  = "Segoe UI"
	fwNormal        = 400
	defaultCharset  = 1
	cleartypeQual   = 5
	ffSwiss         = 0x20
	transparentMode = 1
	taBaseline      = 24
)

// systemFont draws with GDI.
type systemFont struct {
	widths map[widthKey]float64
}

type widthKey struct {
	s    string
	ppem int
}

func newSystemFont() *systemFont { return &systemFont{widths: map[widthKey]float64{}} }

// fontDC is a memory device context with the font of this size selected.
func fontDC(ppem float64) (dc uintptr, done func(), ok bool) {
	dc, _, _ = pCreateCompatibleDC.Call(0)
	if dc == 0 {
		return 0, nil, false
	}
	name, err := windows.UTF16PtrFromString(systemFontName)
	if err != nil {
		pDeleteDC.Call(dc)
		return 0, nil, false
	}
	height := -int32(math.Round(ppem)) // negative: the em, not the line
	font, _, _ := pCreateFont.Call(uintptr(height), 0, 0, 0, fwNormal, 0, 0, 0, defaultCharset, 0, 0, cleartypeQual, ffSwiss,
		uintptr(unsafe.Pointer(name)))
	if font == 0 {
		pDeleteDC.Call(dc)
		return 0, nil, false
	}
	old, _, _ := pSelectObject.Call(dc, font)
	return dc, func() {
		pSelectObject.Call(dc, old)
		pDeleteObject.Call(font)
		pDeleteDC.Call(dc)
	}, true
}

func (f *systemFont) measure(s string, ppem float64) float64 {
	key := widthKey{s, int(math.Round(ppem))}
	if w, ok := f.widths[key]; ok {
		return w
	}
	dc, done, ok := fontDC(ppem)
	if !ok {
		return 0
	}
	defer done()
	u, err := windows.UTF16FromString(s)
	if err != nil || len(u) < 2 {
		return 0
	}
	var size struct{ cx, cy int32 }
	if r, _, _ := pGetTextExtentPoint32.Call(dc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&size))); r == 0 {
		return 0
	}
	f.widths[key] = float64(size.cx)
	return float64(size.cx)
}

// draw writes s with its baseline at (x, y) over what dst holds there: ClearType blends each
// colour channel on its own, so it has to see the real background. False: GDI drew nothing.
func (f *systemFont) draw(dst *image.RGBA, s string, x, y, ppem float64, col color.RGBA) bool {
	w, h := int(f.measure(s, ppem))+4, int(math.Ceil(ppem*2))
	if w <= 4 {
		return false
	}
	left, top := int(math.Round(x))-1, int(math.Round(y-ppem*1.4)) // one pixel of room on the left, for an overhang
	dc, done, ok := fontDC(ppem)
	if !ok {
		return false
	}
	defer done()
	type bitmapInfo struct {
		size                 uint32
		width, height        int32
		planes, bitCount     uint16
		compression, sizeImg uint32
		xPels, yPels         int32
		clrUsed, clrImp      uint32
	}
	bi := bitmapInfo{width: int32(w), height: -int32(h), planes: 1, bitCount: 32}
	bi.size = uint32(unsafe.Sizeof(bi))
	var bits unsafe.Pointer
	dib, _, _ := pCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if dib == 0 || bits == nil {
		return false
	}
	defer pDeleteObject.Call(dib)
	old, _, _ := pSelectObject.Call(dc, dib)
	defer pSelectObject.Call(dc, old)
	pix := unsafe.Slice((*byte)(bits), w*h*4)
	// There and back through the same loop: the frame is RGBA, the section BGRA.
	each := func(fn func(dstPix []byte, sect []byte)) {
		for row := range h {
			for column := range w {
				at := image.Pt(left+column, top+row)
				if !at.In(dst.Rect) {
					continue
				}
				i := dst.PixOffset(at.X, at.Y)
				j := (row*w + column) * 4
				fn(dst.Pix[i:i+4:i+4], pix[j:j+4:j+4])
			}
		}
	}
	each(func(d, b []byte) { b[0], b[1], b[2], b[3] = d[2], d[1], d[0], 0 })
	pSetBkMode.Call(dc, transparentMode)
	pSetTextAlign.Call(dc, taBaseline)
	pSetTextColor.Call(dc, uintptr(col.R)|uintptr(col.G)<<8|uintptr(col.B)<<16)
	u, err := windows.UTF16FromString(s)
	if err != nil {
		return false
	}
	pTextOut.Call(dc, 1, uintptr(int32(math.Round(y))-int32(top)), uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1))
	pGdiFlush.Call()
	each(func(d, b []byte) { d[0], d[1], d[2], d[3] = b[2], b[1], b[0], 0xFF })
	return true
}
