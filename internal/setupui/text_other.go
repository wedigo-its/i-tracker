//go:build !windows

// text_other.go
// Outside Windows there is no box, only its tests, and they draw with the embedded font

package setupui

import (
	"image"
	"image/color"
)

type systemFont struct{}

func newSystemFont() *systemFont { return nil }

func (*systemFont) measure(string, float64) float64 { return 0 }

func (*systemFont) draw(*image.RGBA, string, float64, float64, float64, color.RGBA) bool {
	return false
}
