package ui

import (
	"fmt"
	"strings"
	"sync/atomic"

	"raf/internal/lib"
	"raf/internal/term"
	"raf/internal/zotero"
)

// zotero reads the Zotero library once, the first time it is shown.
func (a *App) zotero() (*zotero.Data, error) {
	if a.zot == nil && a.zotErr == nil {
		a.zot, a.zotErr = zotero.Read(a.zotDir)
	}
	return a.zot, a.zotErr
}

// zoteroItem is the start page item, there when Zotero is.
func zoteroItem(a *App) menuItem {
	return menuItem{
		label: "Import Zotero",
		do: func(a *App) {
			if d, err := a.zotero(); err != nil {
				a.fail(err)
			} else {
				a.push(&importView{d: d})
			}
		},
		prev: func(a *App, w, rows int) []term.Line {
			d, err := a.zotero()
			if err != nil {
				return []term.Line{term.Text(" "+err.Error(), sRed)}
			}
			return plan(a, d)
		},
	}
}

// plan says what an import brings.
func plan(a *App, d *zotero.Data) []term.Line {
	pdfs, noPDF := 0, 0
	var size int64
	for _, x := range d.Items {
		if x.PDF != "" {
			pdfs++
			size += x.Size
		} else {
			noPDF++
		}
	}
	lines := []term.Line{
		term.Text(" Zotero, in "+tilde(d.Dir), sDim),
		nil,
		{{Text: fmt.Sprintf(" %d papers", len(d.Items)), St: sBold}},
		term.Text(fmt.Sprintf(" %d PDFs, %d MB: copied in and renamed", pdfs, size>>20), term.Plain),
	}
	add := func(n int, s string) {
		if n > 0 {
			lines = append(lines, term.Text(fmt.Sprintf(" %d %s", n, s), term.Plain))
		}
	}
	add(noPDF, "without a PDF: listed with !")
	add(d.Collections, "collections become tags")
	switch {
	case d.Notes > 0 && d.Highlights > 0:
		add(d.Notes, fmt.Sprintf("notes and %d highlights go to md/", d.Highlights))
	case d.Notes > 0:
		add(d.Notes, "notes go to md/")
	default:
		add(d.Highlights, "highlights go to md/")
	}
	return append(lines, nil,
		term.Text(" Zotero is not changed.", sDim),
		term.Text(" Papers already in raf are skipped.", sDim))
}

// tilde writes home as ~.
func tilde(p string) string {
	if h := homeDir(); h != "" && (p == h || strings.HasPrefix(p, h+"/")) {
		return "~" + p[len(h):]
	}
	return p
}

// importView brings a Zotero library in: the plan, then a progress bar
// while the files copy, then what came in.
type importView struct {
	d    *zotero.Data
	done atomic.Int64 // items done, while it runs
	end  chan zotero.Report
	r    *zotero.Report
}

// Typing while it runs, so q and ctrl-r wait for it.
func (v *importView) Typing() bool { return v.end != nil && v.r == nil }

func (v *importView) start(a *App) {
	have := append([]*lib.Paper(nil), a.papers...)
	v.end = make(chan zotero.Report, 1)
	go func() {
		v.end <- zotero.Import(a.lib, v.d.Items, have, func(n int) { v.done.Store(int64(n)) })
	}()
}

func (v *importView) Draw(a *App, w, h int) []term.Line {
	var lines []term.Line
	switch {
	case v.end == nil:
		lines = plan(a, v.d)
	case v.r == nil:
		select {
		case r := <-v.end:
			v.r = &r
			a.scan()
			return v.Draw(a, w, h)
		default:
		}
		a.busy = true
		n, all := int(v.done.Load()), len(v.d.Items)
		lines = []term.Line{nil, {{Text: " Copying "}, {Text: fmt.Sprintf("%d/%d", n, all), St: sBold}}, nil,
			bar(n, all, min(w-6, 60))}
	default:
		lines = report(v.r)
	}
	return frame(w, h, w-2, term.Line{{Text: "import zotero", St: sBold}}, lines, nil)
}

// bar is a progress bar, gold on dim.
func bar(n, all, w int) term.Line {
	full := 0
	if all > 0 {
		full = n * w / all
	}
	return term.Line{{Text: " "}, {Text: strings.Repeat("█", full), St: term.Style{FG: cGold}},
		{Text: strings.Repeat("░", w-full), St: sDim}}
}

// report says what an import did.
func report(r *zotero.Report) []term.Line {
	lines := []term.Line{nil, {{Text: fmt.Sprintf(" %d papers in.", r.Added), St: sBold}}}
	if r.NoPDF > 0 {
		lines = append(lines, term.Text(fmt.Sprintf(" %d of them without a PDF: listed with !", r.NoPDF), term.Plain))
	}
	if r.Have > 0 {
		lines = append(lines, term.Text(fmt.Sprintf(" %d already in raf: skipped.", r.Have), term.Plain))
	}
	if r.Twice > 0 {
		lines = append(lines, term.Text(fmt.Sprintf(" %d in Zotero twice: one kept.", r.Twice), term.Plain))
	}
	if r.Failed > 0 {
		lines = append(lines, term.Text(fmt.Sprintf(" %d failed: %v", r.Failed, r.Err), sRed))
	}
	return lines
}

func (v *importView) Hints(a *App) []string {
	switch {
	case v.end == nil:
		return []string{"a: import", "h: back"}
	case v.r == nil:
		return []string{"copying. Zotero is not changed."}
	}
	return []string{"h: back"}
}

func (v *importView) Key(a *App, k string) {
	switch {
	case v.end == nil && k == "a":
		v.start(a)
	case v.Typing():
	case k == "h", k == "esc", k == "left", v.r != nil && (k == "l" || k == "enter"):
		a.pop()
	}
}
