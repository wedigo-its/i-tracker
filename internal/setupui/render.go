// render.go
// What the setup box looks like, drawn in pure Go into an RGBA buffer
// Version: 2026.11.30

package setupui

// The look of the GoDesk setup (2026-11-30, from 2026-11-11 small and left-aligned):
// a plain rectangle, the small wedigo logo in the top left corner, the i-Tracker
// logo, symbol and wordmark, large and centred on top, then the bar in the blue of
// the logo and a small status line, centred on the same axis. The geometry is the
// one of godesk/internal/setupui/render.go, only logos and the colour of the bar
// are i-Tracker's. Drawn in pure Go, so the look is testable without a window and the
// setup needs neither cgo nor GDI+. On Windows GDI sets the text in Segoe UI
// with ClearType (text_windows.go); elsewhere, and should GDI give nothing, the
// embedded Inter through x/image/font/sfnt. The logos are PNGs rendered once
// with Chrome from internal/web/static/logo.svg and wordmark.svg (and the
// wedigo logo of the GoDesk setup), because the SVGs use gradients and filters
// no Go renderer draws, and scaled down here for each display scale.

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

//go:embed assets/i-tracker-icon.png
var iconPNG []byte

//go:embed assets/i-tracker-wordmark.png
var wordmarkPNG []byte

//go:embed assets/wedigo.png
var wedigoPNG []byte

//go:embed assets/Inter-Regular.otf
var interRegular []byte

// The box at 96 dpi, with the geometry of the GoDesk setup. The i-Tracker logo, symbol and
// wordmark together, stands centred in it; everything below is centred on the same axis.
const (
	boxWidth = 480
	boxPad   = 24

	logoTop    = 44
	squareSize = 88
	logoGap    = 16
	wordH      = 56
	wordW      = 472 * wordH / 95.0 // the viewBox of wordmark.svg
	logoLeft   = (boxWidth - squareSize - logoGap - wordW) / 2.0

	// The symbol's PNG has room for the shadow: 80 x 84 units, the square 58 of them, at 11, 11.
	iconScale  = squareSize / 58.0
	iconMargin = 11 * iconScale
	iconW      = 80 * iconScale
	iconH      = 84 * iconScale
	wedigoW    = 84
	wedigoH    = wedigoW * 81 / 267.0
	wedigoTop  = 14

	barY, barH = 184, 8
	textTop    = 202
	textSize   = 13
	textLine   = 18

	buttonH   = 40
	buttonGap = 8
	buttonPad = 16
)

// The colours are the light theme of the dashboard (wedigo-tokens.css,
// look_test.go holds them to it); the bar has the blue of the Acmefyer and
// Spherifyer setups (2026-11-30), not a theme colour.
var (
	colCard   = color.RGBA{0xFF, 0xFF, 0xFF, 0xFF} // --surface
	colTrack  = color.RGBA{0xE2, 0xE8, 0xF0, 0xFF} // --border
	colBorder = color.RGBA{0xCB, 0xD5, 0xE1, 0xFF} // --border-strong
	colText   = color.RGBA{0x0F, 0x17, 0x2A, 0xFF} // --heading
	colSecond = color.RGBA{0x56, 0x65, 0x7B, 0xFF} // --muted
	colSignal = color.RGBA{0xDC, 0x26, 0x26, 0xFF} // --crit
	colAccent = color.RGBA{0x04, 0x4F, 0x76, 0xFF} // the blue of the Acmefyer and Spherifyer setup bars (2026-11-30)
)

// view is everything one frame depends on.
type view struct {
	scale    float64
	lang     string
	status   Text
	failed   bool
	progress float64 // 0..1
	sheen    float64 // 0..1, where the highlight on the bar is
}

// button is one button of the failed box, in frame pixels.
type button struct {
	rect image.Rectangle
	text Text
}

// art holds the decoded logos and the font, and the last static frame.
type art struct {
	icon, word, wedigo image.Image
	face               *sfnt.Font
	buf                sfnt.Buffer
	raster             *vector.Rasterizer
	sys                *systemFont // what Windows draws with; nil elsewhere, then the embedded font

	baseKey  view // zero in the moving fields
	base     *image.RGBA
	baseOpen bool
}

func newArt() (*art, error) {
	a := &art{raster: &vector.Rasterizer{}, sys: newSystemFont()}
	var err error
	if a.icon, err = png.Decode(bytes.NewReader(iconPNG)); err != nil {
		return nil, fmt.Errorf("icon: %w", err)
	}
	if a.word, err = png.Decode(bytes.NewReader(wordmarkPNG)); err != nil {
		return nil, fmt.Errorf("wordmark: %w", err)
	}
	if a.wedigo, err = png.Decode(bytes.NewReader(wedigoPNG)); err != nil {
		return nil, fmt.Errorf("wedigo logo: %w", err)
	}
	if a.face, err = sfnt.Parse(interRegular); err != nil {
		return nil, fmt.Errorf("font: %w", err)
	}
	return a, nil
}

func px(v, scale float64) int { return int(math.Round(v * scale)) }

// measure returns the width of s in pixels at ppem.
func (a *art) measure(s string, ppem float64) float64 {
	if a.sys != nil {
		if w := a.sys.measure(s, ppem); w > 0 {
			return w
		}
	}
	size := fixed.Int26_6(ppem * 64)
	w := fixed.Int26_6(0)
	for _, r := range s {
		gi, err := a.face.GlyphIndex(&a.buf, r)
		if err != nil {
			continue
		}
		if adv, err := a.face.GlyphAdvance(&a.buf, gi, size, font.HintingNone); err == nil {
			w += adv
		}
	}
	return float64(w) / 64
}

// wrap breaks s into lines of at most width pixels, at spaces.
func (a *art) wrap(s string, ppem, width float64) []string {
	var lines []string
	line := ""
	for _, word := range strings.Fields(s) {
		next := word
		if line != "" {
			next = line + " " + word
		}
		if line != "" && a.measure(next, ppem) > width {
			lines = append(lines, line)
			next = word
		}
		line = next
	}
	return append(lines, line)
}

// lines is the status line, wrapped to the width of the bar.
func (a *art) lines(v view) []string {
	return a.wrap(v.status.in(v.lang), textSize*v.scale, float64(px(boxWidth-2*boxPad, v.scale)))
}

// size is the frame size for v in pixels; a failed box is taller, for its buttons.
func (a *art) size(v view) (w, h int) {
	logical := float64(textTop + len(a.lines(v))*textLine + boxPad - 4)
	if v.failed {
		logical += float64(buttonH + boxPad - 8)
	}
	return px(boxWidth, v.scale), px(logical, v.scale)
}

// buttons are the buttons of a failed box, right-aligned; empty otherwise.
func (a *art) buttons(v view) []button {
	if !v.failed {
		return nil
	}
	w, h := a.size(v)
	y1 := h - px(boxPad-4, v.scale)
	y0 := y1 - px(buttonH, v.scale)
	x1 := w - px(boxPad, v.scale)
	var out []button
	for _, t := range []Text{textClose, textOpenLog} {
		bw := px(buttonPad*2, v.scale) + int(math.Ceil(a.measure(t.in(v.lang), textSize*v.scale)))
		out = append(out, button{image.Rect(x1-bw, y0, x1, y1), t})
		x1 -= bw + px(buttonGap, v.scale)
	}
	return out
}

// frame draws v. The logos, the text and the frame stay as they are between
// two frames, so they are drawn once and only the bar is redrawn on a copy.
func (a *art) frame(v view) *image.RGBA {
	key := v
	key.progress, key.sheen = 0, 0
	if !a.baseOpen || key != a.baseKey {
		a.base, a.baseKey, a.baseOpen = a.drawBase(v), key, true
	}
	out := image.NewRGBA(a.base.Bounds())
	copy(out.Pix, a.base.Pix)
	a.drawBar(out, v)
	return out
}

func (a *art) drawBase(v view) *image.RGBA {
	w, h := a.size(v)
	s := v.scale
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(colCard), image.Point{}, draw.Src)

	logo := func(src image.Image, x, y, lw, lh float64) {
		r := image.Rect(px(x, s), px(y, s), px(x+lw, s), px(y+lh, s))
		draw.CatmullRom.Scale(dst, r, src, src.Bounds(), draw.Over, nil)
	}
	logo(a.icon, logoLeft-iconMargin, logoTop-iconMargin, iconW, iconH)
	logo(a.word, logoLeft+squareSize+logoGap, logoTop+(squareSize-wordH)/2.0, wordW, wordH)
	logo(a.wedigo, boxPad, wedigoTop, wedigoW, wedigoH)

	centred := func(line string, top float64, col color.RGBA) {
		x := (float64(w) - a.measure(line, textSize*s)) / 2
		a.drawText(dst, line, math.Round(x), math.Round((top+textSize)*s), textSize*s, col)
	}
	col := colSecond
	if v.failed {
		col = colSignal
	}
	for i, line := range a.lines(v) {
		centred(line, float64(textTop+i*textLine), col)
	}
	for _, b := range a.buttons(v) {
		a.fillRound(dst, b.rect, float64(px(4, s)), image.NewUniform(colBorder))
		a.fillRound(dst, b.rect.Inset(max(px(1, s), 1)), float64(px(3, s)), image.NewUniform(colCard))
		label := b.text.in(v.lang)
		x := float64(b.rect.Min.X) + (float64(b.rect.Dx())-a.measure(label, textSize*s))/2
		y := float64(b.rect.Min.Y) + (float64(b.rect.Dy())+textSize*s*0.72)/2
		a.drawText(dst, label, math.Round(x), math.Round(y), textSize*s, colText)
	}

	// The hairline around the box: the window has no frame of its own.
	t := max(px(1, s), 1)
	for _, r := range []image.Rectangle{image.Rect(0, 0, w, t), image.Rect(0, h-t, w, h), image.Rect(0, 0, t, h), image.Rect(w-t, 0, w, h)} {
		draw.Draw(dst, r, image.NewUniform(colBorder), image.Point{}, draw.Src)
	}
	return dst
}

func (a *art) drawBar(dst *image.RGBA, v view) {
	s := v.scale
	track := image.Rect(px(boxPad, s), px(barY, s), px(boxWidth-boxPad, s), px(barY+barH, s))
	radius := float64(track.Dy()) / 2
	a.fillRound(dst, track, radius, image.NewUniform(colTrack))
	p := min(max(v.progress, 0), 1)
	if v.failed {
		p = 1
	}
	if p == 0 {
		return
	}
	fill := track
	fill.Max.X = track.Min.X + max(int(math.Round(p*float64(track.Dx()))), track.Dy())
	var paint image.Image = image.NewUniform(colAccent)
	switch {
	case v.failed:
		paint = image.NewUniform(colSignal)
	case p < 1:
		paint = sheenPaint{center: float64(fill.Min.X) + v.sheen*float64(fill.Dx()), width: 48 * s}
	}
	a.fillRound(dst, fill, radius, paint)
}

// sheenPaint is the blue with a soft highlight, which shows that the setup is
// alive while a step takes its time.
type sheenPaint struct{ center, width float64 }

func (p sheenPaint) ColorModel() color.Model { return color.RGBAModel }
func (p sheenPaint) Bounds() image.Rectangle { return image.Rect(-1<<20, -1<<20, 1<<20, 1<<20) }
func (p sheenPaint) At(x, _ int) color.Color {
	d := (float64(x) - p.center) / p.width
	glow := 0.35 * math.Exp(-d*d)
	mix := func(c uint8) uint8 { return uint8(float64(c) + (255-float64(c))*glow) }
	return color.RGBA{mix(colAccent.R), mix(colAccent.G), mix(colAccent.B), 0xFF}
}

// fillRound fills r with rounded corners, antialiased.
func (a *art) fillRound(dst *image.RGBA, r image.Rectangle, radius float64, paint image.Image) {
	w, h := float32(r.Dx()), float32(r.Dy())
	q := float32(radius)
	k := q * 0.44771525 // the distance of a cubic's control point for a quarter circle
	ra := a.raster
	ra.Reset(r.Dx(), r.Dy())
	ra.MoveTo(q, 0)
	ra.LineTo(w-q, 0)
	ra.CubeTo(w-k, 0, w, k, w, q)
	ra.LineTo(w, h-q)
	ra.CubeTo(w, h-k, w-k, h, w-q, h)
	ra.LineTo(q, h)
	ra.CubeTo(k, h, 0, h-k, 0, h-q)
	ra.LineTo(0, q)
	ra.CubeTo(0, k, k, 0, q, 0)
	ra.ClosePath()
	ra.Draw(dst, r, paint, r.Min)
}

// drawText sets one line with its baseline at y.
func (a *art) drawText(dst *image.RGBA, s string, x, y, ppem float64, col color.RGBA) {
	if a.sys != nil && a.sys.draw(dst, s, x, y, ppem, col) {
		return
	}
	size := fixed.Int26_6(ppem * 64)
	width := int(math.Ceil(a.measure(s, ppem))) + 2
	height := int(math.Ceil(ppem * 1.6))
	baseline := float32(math.Ceil(ppem * 1.2))
	r := image.Rect(int(x), int(y)-int(baseline), int(x)+width, int(y)-int(baseline)+height)
	ra := a.raster
	ra.Reset(width, height)
	pen := float32(0)
	for _, c := range s {
		gi, err := a.face.GlyphIndex(&a.buf, c)
		if err != nil {
			continue
		}
		segs, err := a.face.LoadGlyph(&a.buf, gi, size, nil)
		if err != nil {
			continue
		}
		at := func(p fixed.Point26_6) (float32, float32) {
			return pen + float32(p.X)/64, baseline + float32(p.Y)/64
		}
		for _, seg := range segs {
			switch seg.Op {
			case sfnt.SegmentOpMoveTo:
				ra.MoveTo(at(seg.Args[0]))
			case sfnt.SegmentOpLineTo:
				ra.LineTo(at(seg.Args[0]))
			case sfnt.SegmentOpQuadTo:
				x1, y1 := at(seg.Args[0])
				x2, y2 := at(seg.Args[1])
				ra.QuadTo(x1, y1, x2, y2)
			case sfnt.SegmentOpCubeTo:
				x1, y1 := at(seg.Args[0])
				x2, y2 := at(seg.Args[1])
				x3, y3 := at(seg.Args[2])
				ra.CubeTo(x1, y1, x2, y2, x3, y3)
			}
		}
		ra.ClosePath()
		if adv, err := a.face.GlyphAdvance(&a.buf, gi, size, font.HintingNone); err == nil {
			pen += float32(adv) / 64
		}
	}
	ra.Draw(dst, r, image.NewUniform(col), image.Point{})
}
