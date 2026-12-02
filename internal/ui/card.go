package ui

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"raf/internal/config"
	"raf/internal/lib"
	"raf/internal/term"
)

// notesHead is the start of a notes file, kept until the file changes.
type notesHead struct {
	mod   time.Time
	lines []string
}

// notesOf reads the first lines of a paper's notes, nil if it has none.
func (a *App) notesOf(p *lib.Paper) []string {
	path := a.lib.NotesPath(p.Name)
	fi, err := os.Stat(path)
	if err != nil {
		return nil
	}
	if h, ok := a.notes[path]; ok && h.mod.Equal(fi.ModTime()) {
		return h.lines
	}
	var lines []string
	if f, err := os.Open(path); err == nil {
		b, _ := io.ReadAll(io.LimitReader(f, 8192))
		f.Close()
		lines = strings.Split(strings.TrimRight(string(bytes.ToValidUTF8(b, nil)), "\n"), "\n")
	}
	a.notes[path] = notesHead{fi.ModTime(), lines}
	return lines
}

// card draws a paper as a card: a box with its title in its tier color,
// stars, authors, tags; under the box where
// the ? words are found, its notes and abstract, as far as rows go.
func (a *App) card(p *lib.Paper, w, rows int, words []string) []term.Line {
	if w < 12 {
		return nil
	}
	iw := w - 4 // inside "│ " and " │"
	edge := term.Style{FG: tierColors[p.Tier]}
	if a.cfg.RatingSystem.Numeric() || p.Tier == lib.Common {
		edge = sDim
	}

	var body []term.Line
	off := 0
	for _, ln := range wrap(p.Title, iw) {
		body = append(body, a.title(p, ln, sBold, off))
		off += utf8.RuneCountInString(ln)
	}
	var left, right term.Line
	switch a.cfg.RatingSystem {
	case config.Stars:
		left = starLine(p.Rating)
	case config.Grade:
		left = term.Text(grade(p.Rating), sBold)
	default:
		st := edge
		st.Bold = p.Tier >= lib.Rare
		right = term.Text(p.Tier.String(), st)
	}
	if p.Lineage {
		body = append(body, term.Text("Lineage", term.Style{FG: cLineage}))
	}
	if p.Star {
		right = append(term.Line{{Text: "★ ", St: term.Style{FG: cGold, Bold: true}}}, right...)
	}
	body = append(body, spread(left, right, iw), nil)
	for _, ln := range wrap(p.Authors, iw) {
		body = append(body, term.Text(ln, term.Plain))
	}
	meta := strings.Join(nonEmpty(p.Year, p.Venue), " · ")
	for _, ln := range wrap(meta, iw) {
		body = append(body, term.Text(ln, sDim))
	}
	if len(p.Tags) > 0 {
		body = append(body, nil)
		body = append(body, chips(p.Tags, iw)...)
	}
	body = append(body, nil, term.Text(statusText(p), sDim))
	if l := a.placeLine(p, iw); l != nil {
		body = append(body, l)
	}

	out := []term.Line{term.Text("╭"+strings.Repeat("─", w-2)+"╮", edge)}
	for _, l := range body {
		row := term.Line{{Text: "│ ", St: edge}}
		row = append(row, fit(l, iw)...)
		out = append(out, append(row, term.Seg{Text: " │", St: edge}))
	}
	out = append(out, term.Text("╰"+strings.Repeat("─", w-2)+"╯", edge))

	if p.PDF == "" {
		out = append(out, term.Text(fmt.Sprintf(" pdf missing: pdf/%s.pdf", p.Name), sRed))
	}
	if p.Err != nil {
		out = append(out, term.Text(" "+p.Err.Error(), sRed))
	}
	if s := a.snippet(p, words); len(words) > 0 && s != "" {
		out = append(out, nil, term.Line{{Text: " found", St: sBold},
			{Text: fmt.Sprintf(" %d times", a.hits(p, words)), St: sDim}})
		for _, ln := range wrap(s, w-2) {
			out = append(out, append(term.Line{{Text: " "}}, highlight(ln, words)...))
		}
	}
	if notes := a.notesOf(p); len(notes) > 0 {
		out = append(out, nil, term.Text(" notes", sBold))
		for _, n := range notes {
			for _, ln := range wrap(n, w-2) {
				out = append(out, term.Text(" "+ln, term.Plain))
			}
		}
	}
	out = append(out, a.lightLines(p, w)...)
	if p.Abstract != "" {
		out = append(out, nil, term.Text(" abstract", sBold))
		for _, ln := range wrap(p.Abstract, w-2) {
			out = append(out, term.Text(" "+ln, sDim))
		}
	}
	if len(out) > rows {
		out = out[:rows]
	}
	return out
}

// highlight draws the words in s gold.
func highlight(s string, words []string) term.Line {
	low := strings.ToLower(s)
	if len(low) != len(s) {
		return term.Text(s, term.Plain) // lowercase changed the bytes: no marks
	}
	on := make([]bool, len(s))
	for _, w := range words {
		for i := 0; w != ""; {
			j := strings.Index(low[i:], w)
			if j < 0 {
				break
			}
			for k := i + j; k < i+j+len(w); k++ {
				on[k] = true
			}
			i += j + len(w)
		}
	}
	var l term.Line
	for i := 0; i < len(s); {
		j := i
		for j < len(s) && on[j] == on[i] {
			j++
		}
		st := term.Plain
		if on[i] {
			st = term.Style{FG: cGold, Bold: true}
		}
		l = append(l, term.Seg{Text: s[i:j], St: st})
		i = j
	}
	return l
}

// starLine is ★★★☆☆, gold stars on dim ones.
func starLine(n int) term.Line {
	return term.Line{
		{Text: strings.Repeat("★", n), St: term.Style{FG: cGold}},
		{Text: strings.Repeat("☆", 5-n), St: sDim},
	}
}

// chips draws tags as colored chips, wrapped to w.
func chips(tags []string, w int) []term.Line { return chipsOf(tags, tags, w) }

// chipsOf draws labels as chips in the colors of their tags.
func chipsOf(labels, tags []string, w int) []term.Line {
	var out []term.Line
	var l term.Line
	for i, t := range tags {
		c := " " + trunc(labels[i], w-2) + " "
		if len(l) > 0 && width(l)+1+term.Width(c) > w {
			out = append(out, l)
			l = nil
		}
		if len(l) > 0 {
			l = append(l, term.Seg{Text: " "})
		}
		l = append(l, term.Seg{Text: c, St: term.Style{FG: cInk, BG: chipColor(t)}})
	}
	return append(out, l)
}

// statusText is the status line of a card.
func statusText(p *lib.Paper) string {
	switch {
	case p.Status == lib.Read && p.Finished != "":
		return "read " + p.Finished
	case p.Status == lib.Reading && p.LastOpened() != "":
		return "reading · opened " + p.LastOpened()
	case p.Added != "":
		return p.Status.String() + " · added " + p.Added
	}
	return p.Status.String()
}

func nonEmpty(ss ...string) []string {
	var out []string
	for _, s := range ss {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// wrap breaks text into lines of at most w cells, at spaces when it can.
func wrap(s string, w int) []string {
	if w < 1 {
		return nil
	}
	var out []string
	line := ""
	for _, word := range strings.Fields(s) {
		for term.Width(word) > w { // a word longer than a line
			if line != "" {
				out = append(out, line)
				line = ""
			}
			cut := term.Cut(word, w)
			if cut == "" { // a wide char on a 1-cell line
				_, n := utf8.DecodeRuneInString(word)
				cut = word[:n]
			}
			out = append(out, cut)
			word = word[len(cut):]
		}
		switch {
		case line == "":
			line = word
		case term.Width(line)+1+term.Width(word) <= w:
			line += " " + word
		default:
			out = append(out, line)
			line = word
		}
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}
