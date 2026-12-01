// Package sixel draws images in the terminal, the sixel way: six pixel
// rows at a time, in a palette of colors.
package sixel

import (
	"fmt"
	"image"
	"strings"
)

// levels of red, green and blue in the palette: 6 x 7 x 6 = 252 colors,
// more of green, which eyes see best.
const rl, gl, bl = 6, 7, 6

// index is the palette color nearest r, g, b (0-255 each).
func index(r, g, b uint32) int {
	q := func(v uint32, n int) int { return int((v*uint32(n-1) + 127) / 255) }
	return (q(r, rl)*gl+q(g, gl))*bl + q(b, bl)
}

// Encode is an image as a sixel sequence, ready to write to the terminal
// at the cursor.
func Encode(img image.Image) string {
	bnd := img.Bounds()
	w, h := bnd.Dx(), bnd.Dy()
	px := make([]int, w*h) // palette index of each pixel
	used := map[int]bool{}
	for y := range h {
		for x := range w {
			r, g, b, _ := img.At(bnd.Min.X+x, bnd.Min.Y+y).RGBA()
			i := index(r>>8, g>>8, b>>8)
			px[y*w+x] = i
			used[i] = true
		}
	}
	var s strings.Builder
	s.WriteString("\x1bP0;1;0q") // pixels not drawn stay as they are
	fmt.Fprintf(&s, "\"1;1;%d;%d", w, h)
	for i := range rl * gl * bl {
		if used[i] {
			r, g, b := i/(gl*bl), i/bl%gl, i%bl
			fmt.Fprintf(&s, "#%d;2;%d;%d;%d", i, r*100/(rl-1), g*100/(gl-1), b*100/(bl-1))
		}
	}
	row := make([]byte, w)
	for top := 0; top < h; top += 6 {
		// The colors of this band of six rows.
		var colors []int
		seen := map[int]bool{}
		for y := top; y < min(top+6, h); y++ {
			for x := range w {
				if c := px[y*w+x]; !seen[c] {
					seen[c] = true
					colors = append(colors, c)
				}
			}
		}
		for n, c := range colors {
			for x := range w {
				var bits byte
				for k := 0; k < 6 && top+k < h; k++ {
					if px[(top+k)*w+x] == c {
						bits |= 1 << k
					}
				}
				row[x] = '?' + bits
			}
			fmt.Fprintf(&s, "#%d", c)
			runs(&s, row)
			if n < len(colors)-1 {
				s.WriteByte('$') // back to the band's start, for the next color
			}
		}
		s.WriteByte('-') // the next band
	}
	s.WriteString("\x1b\\")
	return s.String()
}

// runs writes a row of sixels, a run of one as !n.
func runs(s *strings.Builder, row []byte) {
	for i := 0; i < len(row); {
		j := i
		for j < len(row) && row[j] == row[i] {
			j++
		}
		if n := j - i; n > 3 {
			fmt.Fprintf(s, "!%d%c", n, row[i])
		} else {
			s.Write(row[i:j])
		}
		i = j
	}
}

// Fit scales an image down to fit in w x h pixels, keeping its shape:
// each new pixel is the average of the ones it covers.
func Fit(img image.Image, w, h int) image.Image {
	b := img.Bounds()
	sw, sh := b.Dx(), b.Dy()
	k := min(float64(w)/float64(sw), float64(h)/float64(sh))
	if k >= 1 {
		return img
	}
	nw, nh := max(int(float64(sw)*k), 1), max(int(float64(sh)*k), 1)
	out := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := range nh {
		y0, y1 := y*sh/nh, max((y+1)*sh/nh, y*sh/nh+1)
		for x := range nw {
			x0, x1 := x*sw/nw, max((x+1)*sw/nw, x*sw/nw+1)
			var r, g, bb, n uint32
			for yy := y0; yy < y1; yy++ {
				for xx := x0; xx < x1; xx++ {
					cr, cg, cb, _ := img.At(b.Min.X+xx, b.Min.Y+yy).RGBA()
					r, g, bb, n = r+cr>>8, g+cg>>8, bb+cb>>8, n+1
				}
			}
			i := out.PixOffset(x, y)
			out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = uint8(r/n), uint8(g/n), uint8(bb/n), 255
		}
	}
	return out
}
