// Package term is a tiny terminal layer: raw mode, keys, resize, drawing.
// It is yurt's, plus 24-bit color, cell widths and a cell diff: only
// cells that changed are written, so effects can redraw many times a
// second without flooding the terminal.
package term

import (
	"bufio"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// Color is the default color (0), a 256-color index (Idx) or 24-bit (RGB).
type Color uint32

const (
	isIdx Color = 1 << 24
	isRGB Color = 1 << 25
)

// Idx is a color from the terminal's table. 0-15 follow its theme.
func Idx(i int) Color { return isIdx | Color(i&0xff) }

// RGB is a 24-bit color.
func RGB(r, g, b uint8) Color { return isRGB | Color(r)<<16 | Color(g)<<8 | Color(b) }

// Hex reads "#rrggbb". Bad input gives the default color.
func Hex(s string) Color {
	var r, g, b uint8
	if n, _ := fmt.Sscanf(s, "#%02x%02x%02x", &r, &g, &b); n != 3 {
		return 0
	}
	return RGB(r, g, b)
}

// Parts returns the red, green and blue of a 24-bit color.
func (c Color) Parts() (r, g, b uint8, ok bool) {
	if c&isRGB == 0 {
		return 0, 0, 0, false
	}
	return uint8(c >> 16), uint8(c >> 8), uint8(c), true
}

// Style of a piece of text. The zero Style is plain text.
type Style struct {
	FG, BG            Color
	Bold, Dim, Italic bool
}

// Plain is the default style.
var Plain = Style{}

// Seg is text with one style.
type Seg struct {
	Text string
	St   Style
}

// Line is one screen row.
type Line []Seg

// Text makes a single-segment line.
func Text(s string, st Style) Line { return Line{{s, st}} }

// cell is one screen cell. s is "" for the right half of a wide char.
type cell struct {
	s  string
	st Style
}

// Term is an open terminal.
type Term struct {
	fd     int
	out    *bufio.Writer
	old    *term.State
	W, H   int
	keys   chan string
	resize chan os.Signal

	prev   [][]cell // what is on the screen; nil means draw it all
	prevBG Color

	// CellW and CellH are a cell's size in pixels, 0 when unknown: from
	// the window size, or the terminal's answer to "cell:" (see Open).
	CellW, CellH int

	mu     sync.Mutex
	cond   *sync.Cond
	paused bool
}

// Open puts the terminal in raw mode and starts reading keys.
func Open() (*Term, error) {
	t := &Term{fd: int(os.Stdin.Fd()), out: bufio.NewWriterSize(os.Stdout, 1<<16)}
	t.cond = sync.NewCond(&t.mu)
	if err := t.enter(); err != nil {
		return nil, err
	}
	t.keys = make(chan string, 64)
	t.resize = make(chan os.Signal, 1)
	signal.Notify(t.resize, unix.SIGWINCH)
	go t.read()
	// Ask what the terminal can do: its answers come in as keys, "da:"
	// with its features (4 is sixel images) and "cell:H;W" with a cell's
	// size in pixels. A terminal that does not know a question says nothing.
	t.out.WriteString("\x1b[c\x1b[16t")
	t.out.Flush()
	return t, nil
}

// Image draws a sixel image with its top left at a cell. Draw does not
// know of it: cells drawn over it later rub it out, so a caller keeps the
// cells under it blank, and Forgets them to take it away.
func (t *Term) Image(row, col int, data string) {
	fmt.Fprintf(t.out, "\x1b[%d;%dH%s", row+1, col+1, data)
	t.out.Flush()
}

// Forget makes the next Draw write a block of cells again, to rub out an
// image drawn there.
func (t *Term) Forget(row, col, h, w int) {
	for y := max(row, 0); y < min(row+h, len(t.prev)); y++ {
		for x := max(col, 0); x < min(col+w, len(t.prev[y])); x++ {
			t.prev[y][x].s = "\x00"
		}
	}
}

func (t *Term) enter() error {
	old, err := term.MakeRaw(t.fd)
	if err != nil {
		return err
	}
	t.old = old
	t.out.WriteString("\x1b[?1049h\x1b[?25l\x1b[?1004h") // 1004: focus events
	t.out.Flush()
	t.size()
	t.prev = nil
	return nil
}

func (t *Term) leave() {
	t.out.WriteString("\x1b[?1004l\x1b[0m\x1b[2J\x1b[H\x1b[?25h\x1b[?1049l")
	t.out.Flush()
	if t.old != nil {
		term.Restore(t.fd, t.old)
	}
}

func (t *Term) size() {
	w, h, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || w <= 0 || h <= 0 {
		w, h = 80, 24
	}
	t.W, t.H = w, h
	if ws, err := unix.IoctlGetWinsize(int(os.Stdout.Fd()), unix.TIOCGWINSZ); err == nil && ws.Xpixel > 0 && ws.Ypixel > 0 {
		t.CellW, t.CellH = int(ws.Xpixel)/w, int(ws.Ypixel)/h
	}
}

// Close restores the terminal.
func (t *Term) Close() {
	t.mu.Lock()
	t.paused = true
	t.mu.Unlock()
	signal.Stop(t.resize)
	t.leave()
}

// Suspend gives the terminal back to fn (an editor), then takes it again.
func (t *Term) Suspend(fn func() error) error {
	t.mu.Lock()
	t.paused = true
	t.mu.Unlock()
	t.leave()
	err := fn()
	if e := t.enter(); e != nil && err == nil {
		err = e
	}
	// Drop keys typed for the other program.
	for len(t.keys) > 0 {
		<-t.keys
	}
	t.mu.Lock()
	t.paused = false
	t.cond.Broadcast()
	t.mu.Unlock()
	return err
}

// Next waits for a key. It returns "" after a resize, and "tick" when
// wait (if above zero) runs out first.
func (t *Term) Next(wait time.Duration) string {
	var tick <-chan time.Time
	if wait > 0 {
		tm := time.NewTimer(wait)
		defer tm.Stop()
		tick = tm.C
	}
	select {
	case k := <-t.keys:
		return k
	case <-t.resize:
		t.size()
		t.prev = nil
		return ""
	case <-tick:
		return "tick"
	}
}

func (t *Term) read() {
	buf := make([]byte, 256)
	fds := []unix.PollFd{{Fd: int32(t.fd), Events: unix.POLLIN}}
	for {
		t.mu.Lock()
		for t.paused {
			t.cond.Wait()
		}
		t.mu.Unlock()
		n, err := unix.Poll(fds, 50)
		if err != nil || n == 0 {
			continue
		}
		t.mu.Lock()
		if t.paused {
			t.mu.Unlock()
			continue
		}
		n, err = unix.Read(t.fd, buf)
		t.mu.Unlock()
		if err != nil || n <= 0 {
			continue
		}
		for _, k := range parse(buf[:n]) {
			t.keys <- k
		}
	}
}

func parse(b []byte) []string {
	var keys []string
	for len(b) > 0 {
		c := b[0]
		switch {
		case c == 0x1b:
			if len(b) >= 3 && b[1] == '[' {
				i := 2
				for i < len(b) && (b[i] < 0x40 || b[i] > 0x7e) {
					i++
				}
				if i < len(b) {
					switch string(b[2 : i+1]) {
					case "A":
						keys = append(keys, "up")
					case "B":
						keys = append(keys, "down")
					case "C":
						keys = append(keys, "right")
					case "D":
						keys = append(keys, "left")
					case "H", "1~":
						keys = append(keys, "home")
					case "F", "4~":
						keys = append(keys, "end")
					case "5~":
						keys = append(keys, "pgup")
					case "6~":
						keys = append(keys, "pgdn")
					case "Z":
						keys = append(keys, "shift-tab")
					case "I":
						keys = append(keys, "focus-in")
					case "O":
						keys = append(keys, "focus-out")
					default:
						seq := string(b[2 : i+1])
						if p, ok := strings.CutPrefix(seq, "?"); ok && strings.HasSuffix(p, "c") {
							keys = append(keys, "da:"+strings.TrimSuffix(p, "c")) // what the terminal can do
						} else if p, ok := strings.CutPrefix(seq, "6;"); ok && strings.HasSuffix(p, "t") {
							keys = append(keys, "cell:"+strings.TrimSuffix(p, "t")) // a cell's size in pixels
						}
					}
					b = b[i+1:]
					continue
				}
			}
			keys = append(keys, "esc")
			b = b[1:]
			if len(b) > 0 && b[0] != 0x1b {
				// Alt+key: treat as esc only.
				_, sz := utf8.DecodeRune(b)
				b = b[sz:]
			}
		case c == '\r' || c == '\n':
			keys = append(keys, "enter")
			b = b[1:]
		case c == 127 || c == 8:
			keys = append(keys, "backspace")
			b = b[1:]
		case c == '\t':
			keys = append(keys, "tab")
			b = b[1:]
		case c == 0:
			b = b[1:]
		case c < 32:
			keys = append(keys, "ctrl-"+string(rune('a'+c-1)))
			b = b[1:]
		default:
			r, sz := utf8.DecodeRune(b)
			keys = append(keys, string(r))
			b = b[sz:]
		}
	}
	return keys
}

// sgr is the escape sequence for a style. bg fills in a default background.
func sgr(st Style, bg Color) string {
	var b strings.Builder
	b.WriteString("\x1b[0")
	if st.Bold {
		b.WriteString(";1")
	}
	if st.Dim {
		b.WriteString(";2")
	}
	if st.Italic {
		b.WriteString(";3")
	}
	color(&b, st.FG, 30)
	if st.BG != 0 {
		bg = st.BG
	}
	color(&b, bg, 40)
	b.WriteByte('m')
	return b.String()
}

// color writes one color; base is 30 (text) or 40 (background).
func color(b *strings.Builder, c Color, base int) {
	switch {
	case c&isRGB != 0:
		r, g, bl, _ := c.Parts()
		fmt.Fprintf(b, ";%d;2;%d;%d;%d", base+8, r, g, bl)
	case c&isIdx != 0:
		i := int(c & 0xff)
		switch {
		case i < 8:
			fmt.Fprintf(b, ";%d", base+i)
		case i < 16:
			fmt.Fprintf(b, ";%d", base+60+i-8)
		default:
			fmt.Fprintf(b, ";%d;5;%d", base+8, i)
		}
	}
}

// Clean makes text safe to print: tabs become spaces, control chars become '?'.
func Clean(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return r < 32 || r == 127 || r == utf8.RuneError }) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\t':
			b.WriteString("    ")
		case r < 32 || r == 127 || r == utf8.RuneError:
			b.WriteByte('?')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Draw paints the screen. bg is the screen background (0 default). Only
// cells that changed since the last Draw are written.
// Draw shows lines, writing only the cells that changed. It reports
// whether it wrote the whole screen (after a resize or a new background),
// which rubs out any image.
func (t *Term) Draw(lines []Line, bg Color) (full bool) {
	cur := make([][]cell, t.H)
	for y := range cur {
		row := make([]cell, t.W)
		x := 0
		if y < len(lines) {
		segs:
			for _, s := range lines[y] {
				for _, r := range Clean(s.Text) {
					w := RuneWidth(r)
					if w == 0 { // combining mark: rides on the cell before
						if x > 0 {
							i := x - 1
							if row[i].s == "" && i > 0 {
								i--
							}
							row[i].s += string(r)
						}
						continue
					}
					if x+w > t.W {
						break segs
					}
					row[x] = cell{string(r), s.St}
					if w == 2 {
						row[x+1] = cell{"", s.St}
					}
					x += w
				}
			}
		}
		for ; x < t.W; x++ {
			row[x] = cell{" ", Plain}
		}
		cur[y] = row
	}

	o := t.out
	full = t.prev == nil || len(t.prev) != t.H || len(t.prev[0]) != t.W || t.prevBG != bg
	if full {
		o.WriteString("\x1b[0m\x1b[2J")
	}
	last := ""
	for y, row := range cur {
		cx := -1 // where the terminal's cursor is on this row, -1 unknown
		for x := 0; x < t.W; {
			c := row[x]
			if c.s == "" { // right half of a wide char drawn before
				x++
				continue
			}
			w := 1
			if x+1 < t.W && row[x+1].s == "" {
				w = 2
			}
			if full || c != t.prev[y][x] || (w == 2 && row[x+1] != t.prev[y][x+1]) {
				if cx != x {
					fmt.Fprintf(o, "\x1b[%d;%dH", y+1, x+1)
				}
				if s := sgr(c.st, bg); s != last {
					o.WriteString(s)
					last = s
				}
				o.WriteString(c.s)
				cx = x + w
			}
			x += w
		}
	}
	o.WriteString("\x1b[0m")
	o.Flush()
	t.prev, t.prevBG = cur, bg
	return full
}
