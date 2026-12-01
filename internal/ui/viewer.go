package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"raf/internal/lib"
	"raf/internal/term"
	"raf/internal/viewer"
)

// viewers reads where you are in your papers (zathura, sioyek) and logs
// the days you read them there. Reading done since raf last looked also
// makes an unread paper reading, and asks to mark a finished one read.
// What came before raf ever looked (the first run) only goes in the log.
func (a *App) viewers() {
	d, errs := viewer.Read(viewer.DataHome(), a.papers)
	a.places, a.lights = d.Places, d.Highlights
	if len(errs) > 0 {
		a.fail(errs[0])
	}
	markPath := filepath.Join(cacheDir(), "viewers")
	var mark time.Time
	b, err := os.ReadFile(markPath)
	if err == nil {
		mark, err = time.Parse(time.RFC3339, strings.TrimSpace(string(b)))
	}
	first := err != nil
	var done []*lib.Paper
	for _, p := range a.papers {
		pl, ok := a.places[p.Name]
		if !ok {
			continue
		}
		var keys []string
		if day := pl.Time.Local().Format("2006-01-02"); !slices.Contains(p.Opened, day) {
			p.Opened = append(p.Opened, day)
			slices.Sort(p.Opened)
			keys = append(keys, "opened")
		}
		if !first && pl.Time.After(mark) {
			if p.Status == lib.Unread {
				p.Status = lib.Reading
				keys = append(keys, "status")
			}
			if pl.End() && p.Status != lib.Read {
				done = append(done, p)
			}
		}
		if len(keys) > 0 {
			if err := a.lib.Save(p, keys...); err != nil {
				a.fail(err)
			}
		}
	}
	if os.MkdirAll(cacheDir(), 0o755) == nil {
		os.WriteFile(markPath, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o644)
	}
	a.askRead(done)
}

// askRead asks, one paper at a time, to mark finished papers read.
func (a *App) askRead(ps []*lib.Paper) {
	if len(ps) == 0 {
		return
	}
	p := ps[0]
	a.askYN(fmt.Sprintf("at the end of %s: mark it read?", trunc(p.Title, 40)), func(yes bool) {
		if yes {
			setStatus(p, lib.Read)
			if a.save([]*lib.Paper{p}, "status", "finished") {
				a.cheer([]*lib.Paper{p})
			}
		}
		a.askRead(ps[1:])
	})
}

// progress is a bar of how far through a paper you are: gold, then dim.
func progress(at float64, w int) term.Line {
	full := min(max(int(at*float64(w)+0.5), 0), w)
	if at > 0 && full == 0 {
		full = 1 // started shows
	}
	return term.Line{{Text: strings.Repeat("▰", full), St: term.Style{FG: cGold}},
		{Text: strings.Repeat("▱", w-full), St: sDim}}
}

// placeLine is the card's line of where you are: a bar and the page.
func (a *App) placeLine(p *lib.Paper, w int) term.Line {
	pl, ok := a.places[p.Name]
	if !ok || pl.Pages == 0 {
		return nil
	}
	page := fmt.Sprintf(" page %d of %d", pl.Page, pl.Pages)
	return append(progress(pl.At, min(w-term.Width(page), 20)), term.Seg{Text: page, St: sDim})
}

// lightLines are a paper's sioyek highlights, for the card.
func (a *App) lightLines(p *lib.Paper, w int) []term.Line {
	hs := a.lights[p.Name]
	if len(hs) == 0 {
		return nil
	}
	out := []term.Line{nil, term.Text(" highlights", sBold)}
	for _, h := range hs {
		for i, ln := range wrap(h.Text, w-4) {
			mark := "   "
			if i == 0 {
				mark = " > "
			}
			out = append(out, term.Line{{Text: mark, St: term.Style{FG: cGold}}, {Text: ln}})
		}
		out = append(out, term.Text(fmt.Sprintf("   p. %d", h.Page), sDim))
		for _, ln := range wrap(h.Note, w-4) {
			out = append(out, term.Text("   "+ln, term.Plain))
		}
	}
	return out
}

// lightText is a paper's highlights as text, for ?.
func (a *App) lightText(p *lib.Paper) string {
	var b strings.Builder
	for _, h := range a.lights[p.Name] {
		b.WriteString(h.Text + "\n" + h.Note + "\n")
	}
	return b.String()
}
