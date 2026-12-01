package ui

import (
	"fmt"
	"strings"

	"raf/internal/term"
)

// cursor is a selection inside a scrolling list. n is the list length
// at the last draw, for the counter on the bottom line.
type cursor struct{ sel, top, n int }

// unfocused is set while the terminal has lost focus: no selection bar
// and no animation, like lf.
var unfocused bool

// lister is a view with a cursor.
type lister interface{ cur() *cursor }

// hinter is a view that shows key hints on the bottom line.
type hinter interface {
	Hints(a *App) []string // "key: what" pairs
}

func (c *cursor) move(k string, n, h int) bool {
	switch k {
	case "j", "down":
		c.sel++
	case "k", "up":
		c.sel--
	case "g", "home":
		c.sel = 0
	case "G", "end":
		c.sel = n - 1
	case "ctrl-d", "pgdn":
		c.sel += h / 2
	case "ctrl-u", "pgup":
		c.sel -= h / 2
	default:
		return false
	}
	c.fix(n, h)
	return true
}

func (c *cursor) fix(n, h int) {
	if c.sel >= n {
		c.sel = n - 1
	}
	if c.sel < 0 {
		c.sel = 0
	}
	if h < 1 {
		h = 1
	}
	if c.sel < c.top {
		c.top = c.sel
	}
	if c.sel >= c.top+h {
		c.top = c.sel - h + 1
	}
	if c.top > 0 && c.top > n-h { // no empty rows under a list that fits
		c.top = max(n-h, 0)
	}
}

// rows draws the visible part of a list of n items, the cursor row with
// the selection bar. line makes one item; only visible ones are made, so
// effects off screen don't keep the clock running.
func (c *cursor) rows(n, h int, line func(i int) term.Line) []term.Line {
	c.n = n
	c.fix(n, h)
	var out []term.Line
	for i := c.top; i < n && i < c.top+h; i++ {
		l := line(i)
		if i == c.sel && !unfocused {
			l = append(term.Line(nil), l...)
			for j := range l {
				if l[j].St.BG == 0 { // a mark or a flash shows through
					l[j].St.BG = cSel
				}
			}
		}
		out = append(out, l)
	}
	return out
}

// status is the right side of the bottom line, like lf: how many are
// marked, the / text, then the position.
func status(a *App, v View) term.Line {
	var l term.Line
	add := func(s term.Seg) {
		if len(l) > 0 {
			l = append(l, term.Seg{Text: "  "})
		}
		l = append(l, s)
	}
	if lv, ok := v.(*listView); ok {
		if n := lv.marked(); n > 0 {
			add(term.Seg{Text: fmt.Sprintf(" %d ", n), St: term.Style{BG: cMark}})
		}
		if lv.typing == '/' || lv.query != "" {
			add(term.Seg{Text: "/" + lv.query, St: sYellow})
		}
		if lv.typing == '?' || lv.text != "" {
			add(term.Seg{Text: "?" + lv.text, St: sYellow})
		}
		if lv.text != "" && a.ft.busy() {
			add(term.Seg{Text: fmt.Sprintf("reading PDFs %d/%d", a.ft.done.Load(), a.ft.todo.Load()), St: sDim})
		}
	}
	if c, ok := v.(lister); ok && c.cur().n > 0 {
		add(term.Seg{Text: fmt.Sprintf("%d/%d", c.cur().sel+1, c.cur().n)})
	}
	if l != nil {
		l = append(l, term.Seg{Text: " "}) // keep off the last cell, like lf
	}
	return l
}

// hintLine draws hints like "r: status  s: star".
func hintLine(hs []string) term.Line {
	var l term.Line
	for i, h := range hs {
		if i > 0 {
			l = append(l, term.Seg{Text: "  "})
		}
		k, what, ok := strings.Cut(h, ":")
		if !ok {
			l = append(l, term.Seg{Text: h, St: sDim})
			continue
		}
		l = append(l, term.Seg{Text: k, St: sBold}, term.Seg{Text: ":" + what, St: sDim})
	}
	return l
}

// width of a line in cells.
func width(l term.Line) int {
	n := 0
	for _, s := range l {
		n += term.Width(s.Text)
	}
	return n
}

// fit cuts or pads a line to exactly w cells.
func fit(l term.Line, w int) term.Line {
	var out term.Line
	n := 0
	for _, s := range l {
		txt := term.Clean(s.Text)
		c := term.Width(txt)
		if n+c > w {
			txt = term.Cut(txt, w-n)
			c = term.Width(txt)
		}
		if txt != "" {
			out = append(out, term.Seg{Text: txt, St: s.St})
			n += c
		}
		if n >= w {
			return out
		}
	}
	if n < w {
		out = append(out, term.Seg{Text: strings.Repeat(" ", w-n)})
	}
	return out
}

// trunc cuts s to w cells, ending in … when cut.
func trunc(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if term.Width(s) <= w {
		return s
	}
	return term.Cut(s, w-1) + "…"
}

// pad cuts or pads s to exactly w cells.
func pad(s string, w int) string {
	s = trunc(s, w)
	return s + strings.Repeat(" ", max(w-term.Width(s), 0))
}

// spread puts left and right on one line of w cells.
func spread(left, right term.Line, w int) term.Line {
	if width(right) >= w {
		return fit(right, w)
	}
	gap := w - width(left) - width(right)
	if gap < 1 { // the right side wins: it says where you are
		left, gap = fit(left, w-width(right)-1), 1
	}
	l := append(append(term.Line(nil), left...), term.Seg{Text: strings.Repeat(" ", gap)})
	return append(l, right...)
}

// frame draws a box with one or two panes and the title in the top
// border. right == nil means one pane; lw is the left pane's width.
// It returns exactly h lines.
func frame(w, h, lw int, title term.Line, left, right []term.Line) []term.Line {
	inner := h - 2
	if inner < 1 || w < 6 {
		return nil
	}
	bar := func(n int) string { return strings.Repeat("─", max(n, 0)) }
	top := func(n int) term.Line {
		t := fit(append(append(term.Line{{Text: " "}}, title...), term.Seg{Text: " "}), min(width(title)+2, n-1))
		return append(append(term.Line{{Text: "─", St: sBorder}}, t...), term.Seg{Text: bar(n - 1 - width(t)), St: sBorder})
	}
	row := func(parts ...term.Line) term.Line {
		l := term.Line{{Text: "│", St: sBorder}}
		for _, p := range parts {
			l = append(l, p...)
			l = append(l, term.Seg{Text: "│", St: sBorder})
		}
		return l
	}
	get := func(ls []term.Line, i int) term.Line {
		if i < len(ls) {
			return ls[i]
		}
		return nil
	}
	var out []term.Line
	if right == nil {
		lw = w - 2
		t := append(term.Line{{Text: "┌", St: sBorder}}, top(lw)...)
		out = append(out, append(t, term.Seg{Text: "┐", St: sBorder}))
		for i := 0; i < inner; i++ {
			out = append(out, row(fit(get(left, i), lw)))
		}
		return append(out, term.Text("└"+bar(lw)+"┘", sBorder))
	}
	rw := w - 3 - lw
	t := append(term.Line{{Text: "┌", St: sBorder}}, top(lw)...)
	t = append(t, term.Seg{Text: "┬" + bar(rw) + "┐", St: sBorder})
	out = append(out, t)
	for i := 0; i < inner; i++ {
		out = append(out, row(fit(get(left, i), lw), fit(get(right, i), rw)))
	}
	return append(out, term.Text("└"+bar(lw)+"┴"+bar(rw)+"┘", sBorder))
}

// paneRows is how many content rows a frame of height h has.
func paneRows(h int) int { return max(h-2, 1) }

// menuWidth is the left pane of menus: 2/5, like yurt.
func menuWidth(w int) int { return (w - 3) * 2 / 5 }

// listWidth is the left pane of paper lists: half, so titles have room.
func listWidth(w int) int { return (w - 3) / 2 }

// rightWidth is what is left for the right pane.
func rightWidth(w, lw int) int { return w - 3 - lw }

// page is how far ctrl-d moves.
func page(a *App) int { return paneRows(a.t.H - 1) }
