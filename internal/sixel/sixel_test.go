package sixel

import (
	"image"
	"image/color"
	"strings"
	"testing"
)

func TestEncode(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 8, 7)) // two bands: 6 rows, then 1
	for y := range 7 {
		for x := range 8 {
			c := color.RGBA{255, 255, 255, 255}
			if x < 2 {
				c = color.RGBA{0, 0, 0, 255}
			}
			img.Set(x, y, c)
		}
	}
	s := Encode(img)
	for _, want := range []string{"\x1bP0;1;0q", "\"1;1;8;7", "#0;2;0;0;0", "#251;2;100;100;100", "-", "\x1b\\"} {
		if !strings.Contains(s, want) {
			t.Errorf("no %q in %q", want, s)
		}
	}
	// First band, black: two full columns (~ is all six bits), then six empty (?).
	if !strings.Contains(s, "#0~~!6?$#251??!6~-") {
		t.Errorf("first band: %q", s)
	}
	if strings.Count(s, "-") != 2 {
		t.Errorf("bands: %q", s)
	}
}

func TestFit(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 400, 600))
	if b := Fit(img, 100, 100).Bounds(); b.Dx() != 66 || b.Dy() != 100 {
		t.Errorf("got %v", b)
	}
	if Fit(img, 1000, 1000) != image.Image(img) {
		t.Error("made bigger")
	}
}
