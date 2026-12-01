package ui

import (
	"raf/internal/lib"
	"raf/internal/term"
)

// theme is the colors around the papers: the background, text, dim
// text, frame, selection. Tiers, chips, marks and effects keep their own
// 24-bit colors in every theme.
type theme struct {
	bg, text, dim, border, sel, mark, red, yellow term.Color
}

var themes = map[string]theme{
	// The terminal's own colors (0-15 and its text color), so raf matches
	// lf, git and the rest, like yurt. Dim is the terminal's faint.
	"terminal": {sel: term.Idx(238), mark: term.Idx(97), red: term.Idx(1), yellow: term.Idx(3)},
	// Dark felt, like a card table: cream text, felt-colored frame and
	// selection.
	"table": {
		bg:     term.Hex("#1b352f"),
		text:   term.Hex("#f4ead5"),
		dim:    term.Hex("#83a397"),
		border: term.Hex("#4b7869"),
		sel:    term.Hex("#2e5b4f"),
		mark:   term.Hex("#6b4f8f"),
		red:    term.Hex("#fe5f55"),
		yellow: term.Hex("#f3b958"),
	},
}

// cur is the theme in use.
var cur = themes["terminal"]

// setTheme sets the styles from a theme.
func setTheme(name string) {
	t, ok := themes[name]
	if !ok {
		t = themes["terminal"]
	}
	cur = t
	cRed, cSel, cMark = t.red, t.sel, t.mark
	sDim = term.Style{FG: t.dim, Dim: t.dim == 0}
	sRed = term.Style{FG: t.red, Bold: true}
	sYellow = term.Style{FG: t.yellow}
	sBorder = term.Style{FG: t.border}
	tierColors[lib.Common] = t.text // common papers are plain text
}

// paint gives text with no color of its own the theme's text color.
func paint(lines []term.Line) {
	if cur.text == 0 {
		return
	}
	for _, l := range lines {
		for j := range l {
			if l[j].St.FG == 0 {
				l[j].St.FG = cur.text
			}
		}
	}
}
