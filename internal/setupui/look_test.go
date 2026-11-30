// look_test.go
// The colours of the box are the light theme of the web interface
// Version: 2026.11.30

package setupui

// The setup must not link the web package, so it keeps its own copies of the
// colours, and this test holds them to the light block of wedigo-tokens.css.
// The bar has the blue of the Acmefyer and Spherifyer setups.

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func hexColour(t *testing.T, s string) color.RGBA {
	t.Helper()
	var c color.RGBA
	if _, err := fmt.Sscanf(strings.ToLower(s), "#%02x%02x%02x", &c.R, &c.G, &c.B); err != nil {
		t.Fatalf("colour %q: %v", s, err)
	}
	c.A = 0xFF
	return c
}

func TestLookFollowsTheTheme(t *testing.T) {
	css, err := os.ReadFile(filepath.Join("..", "web", "static", "wedigo-tokens.css"))
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(css), `:root[data-theme="light"] {`)
	if start < 0 {
		t.Fatal("no light theme block in wedigo-tokens.css")
	}
	block := string(css[start:])
	block = block[:strings.Index(block, "}")]
	token := func(name string) color.RGBA {
		m := regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(name) + `:\s*(#[0-9a-fA-F]{6});`).FindStringSubmatch(block)
		if m == nil {
			t.Fatalf("%s not in the light theme", name)
		}
		return hexColour(t, m[1])
	}
	for name, got := range map[string]color.RGBA{
		"--surface": colCard, "--border": colTrack, "--border-strong": colBorder,
		"--heading": colText, "--muted": colSecond, "--crit": colSignal,
	} {
		if want := token(name); got != want {
			t.Errorf("%s: %v, the theme says %v", name, got, want)
		}
	}
	// The bar has the blue of the Acmefyer and Spherifyer setups (2026-11-30), so the installers look alike.
	if hexColour(t, "#044f76") != colAccent {
		t.Errorf("bar colour %v, want the Acmefyer blue #044f76", colAccent)
	}
}
