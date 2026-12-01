package ui

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"raf/internal/lib"
	"raf/internal/sixel"
	"raf/internal/term"
)

// thumbs are pdfs' first pages as sixel images, made in the background a
// couple at once, and kept in ~/.cache/raf/thumbs.
type thumbs struct {
	mu   sync.Mutex
	got  map[string]string // by key: the image, or "" when it could not be made
	sem  chan struct{}
	busy map[string]bool
}

// picture is a sixel image on the screen, or wanted there: its top left
// cell and its size in cells.
type picture struct {
	row, col, h, w int
	key, data      string
}

// thumb is a paper's first page in pw x ph pixels, if it is made; else it
// is started.
func (a *App) thumb(p *lib.Paper, pw, ph int) (data string, ready bool) {
	if a.th == nil {
		a.th = &thumbs{got: map[string]string{}, busy: map[string]bool{}, sem: make(chan struct{}, 2)}
	}
	x := a.th
	key := fmt.Sprintf("%s-%dx%d", p.Hash, pw, ph)
	x.mu.Lock()
	defer x.mu.Unlock()
	if d, ok := x.got[key]; ok {
		return d, true
	}
	if !x.busy[key] {
		x.busy[key] = true
		go x.make(key, p.PDF, pw, ph)
	}
	a.busy = true // draw again when it is made
	return "", false
}

// make renders a page with pdftoppm, fits it in the box and encodes it,
// or reads it from the cache.
func (x *thumbs) make(key, pdf string, pw, ph int) {
	x.sem <- struct{}{}
	defer func() { <-x.sem }()
	path := filepath.Join(cacheDir(), "thumbs", key+".six")
	data := ""
	if b, err := os.ReadFile(path); err == nil {
		data = string(b)
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "pdftoppm", "-png", "-f", "1", "-l", "1", "-singlefile",
			"-scale-to-x", "-1", "-scale-to-y", strconv.Itoa(ph), pdf).Output()
		if img, derr := png.Decode(bytes.NewReader(out)); err == nil && derr == nil {
			data = sixel.Encode(sixel.Fit(img, pw, ph))
			if os.MkdirAll(filepath.Dir(path), 0o755) == nil {
				os.WriteFile(path, []byte(data), 0o644)
			}
		}
	}
	x.mu.Lock()
	x.got[key] = data
	delete(x.busy, key)
	x.mu.Unlock()
}

// thumbCard is a paper's card with its first page on top, when the
// terminal shows sixel images and there is room. row and col are where
// the card starts on the screen. Until the image is made, its place
// stays blank, so the card does not jump.
func (a *App) thumbCard(p *lib.Paper, w, rows int, words []string, row, col int) []term.Line {
	cw, ch := a.t.CellW, a.t.CellH
	if !a.sixel || cw == 0 || ch == 0 || p.PDF == "" || p.Hash == "" || rows < 16 || w < 20 {
		return a.card(p, w, rows, words)
	}
	hc := min(rows/2, 24)
	wc := w - 2
	pw, ph := wc*cw, hc*ch/6*6 // sixels go six pixel rows at a time
	data, ready := a.thumb(p, pw, ph)
	if ready && data == "" {
		return a.card(p, w, rows, words) // no image could be made
	}
	if ready { // centered: a page is narrower than the card
		left := max((wc-(pixelWidth(data)+cw-1)/cw)/2, 0)
		a.want = &picture{row: row, col: col + 1 + left, h: hc, w: wc - left, key: p.Hash + strconv.Itoa(pw) + "x" + strconv.Itoa(ph), data: data}
	}
	return append(make([]term.Line, hc), a.card(p, w, rows-hc, words)...)
}

// placeImage puts the image this frame wants on the screen. An image that
// is no longer wanted, or moved, is rubbed out first: the next frame
// writes its cells again, then draws the new one.
func (a *App) placeImage(full bool) {
	w := a.want
	a.want = nil
	if old := a.img; old != nil && (w == nil || w.key != old.key || w.row != old.row || w.col != old.col) {
		a.t.Forget(old.row, old.col, old.h, old.w)
		a.img = nil
		if w != nil {
			a.wake(time.Millisecond)
		}
		return
	}
	if w != nil && (a.img == nil || full) {
		a.t.Image(w.row, w.col, w.data)
		a.img = w
	}
}

// pixelWidth is a sixel image's width, from its "1;1;W;H header.
func pixelWidth(data string) int {
	_, rest, _ := strings.Cut(data, "\"1;1;")
	w, _, _ := strings.Cut(rest, ";")
	n, _ := strconv.Atoi(w)
	return n
}

// sixelIn reports whether a terminal's answer to "what can you do" has
// sixel images (feature 4).
func sixelIn(da string) bool {
	for _, f := range strings.Split(da, ";") {
		if f == "4" {
			return true
		}
	}
	return false
}
