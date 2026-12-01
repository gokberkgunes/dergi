package ui

import (
	"sort"
	"strconv"
	"strings"

	"raf/internal/lib"
	"raf/internal/term"
)

// tagRow is one tag of the tree. tag "" is the papers with no tags.
type tagRow struct {
	tag   string
	depth int
	n     int // papers with this tag or one under it
}

// tagTree is every tag and its parents, each counted once per paper,
// sorted as a tree, with the untagged papers last.
func tagTree(ps []*lib.Paper) []tagRow {
	counts := map[string]int{}
	untagged := 0
	for _, p := range ps {
		if len(p.Tags) == 0 {
			untagged++
		}
		seen := map[string]bool{}
		for _, t := range p.Tags {
			parts := strings.Split(t, "/")
			for i := range parts {
				pre := strings.Join(parts[:i+1], "/")
				if !seen[pre] {
					seen[pre] = true
					counts[pre]++
				}
			}
		}
	}
	var rows []tagRow
	for t, n := range counts {
		rows = append(rows, tagRow{t, strings.Count(t, "/"), n})
	}
	sort.Slice(rows, func(i, j int) bool { return treeLess(rows[i].tag, rows[j].tag) })
	if untagged > 0 {
		rows = append(rows, tagRow{"", 0, untagged})
	}
	return rows
}

// treeLess orders tags part by part, so flow/x stays under flow and
// before flow-x.
func treeLess(a, b string) bool {
	pa, pb := strings.Split(a, "/"), strings.Split(b, "/")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if pa[i] != pb[i] {
			return pa[i] < pb[i]
		}
	}
	return len(pa) < len(pb)
}

// tagLine is a tag in the tree: indented, its last part in its color.
func tagLine(r tagRow, w int) term.Line {
	name, st := "untagged", sDim
	if r.tag != "" {
		name = r.tag[strings.LastIndex(r.tag, "/")+1:]
		st = term.Style{FG: chipColor(r.tag), Bold: r.depth == 0}
	}
	left := term.Line{{Text: " " + strings.Repeat("  ", r.depth)}, {Text: name, St: st}}
	return spread(left, term.Line{{Text: strconv.Itoa(r.n) + " ", St: sDim}}, w)
}

func tagLines(rows []tagRow, w, h int) []term.Line {
	if len(rows) == 0 {
		return []term.Line{term.Text(" no papers", sDim)}
	}
	var out []term.Line
	for i := 0; i < len(rows) && i < h; i++ {
		out = append(out, tagLine(rows[i], w))
	}
	return out
}

// tagPred is what a tag row lists.
func tagPred(tag string) func(p *lib.Paper) bool {
	if tag == "" {
		return func(p *lib.Paper) bool { return len(p.Tags) == 0 }
	}
	return func(p *lib.Paper) bool { return p.HasTag(tag) }
}

// tagsView is the tag tree on the left, the selected tag's papers on the
// right.
type tagsView struct {
	c    cursor
	rows []tagRow
	gen  int
}

func (v *tagsView) cur() *cursor { return &v.c }

func (v *tagsView) Draw(a *App, w, h int) []term.Line {
	if v.rows == nil || v.gen != a.gen {
		v.rows, v.gen = tagTree(a.papers), a.gen
	}
	lw := menuWidth(w)
	rows := paneRows(h)
	title := term.Line{{Text: "tags", St: sBold}}
	if len(v.rows) == 0 {
		return frame(w, h, lw, title, []term.Line{term.Text(" no papers", sDim)}, []term.Line{})
	}
	left := v.c.rows(len(v.rows), rows, func(i int) term.Line { return tagLine(v.rows[i], lw) })
	right := a.paperRows(a.pick(tagPred(v.rows[v.c.sel].tag), "", ""), rightWidth(w, lw), rows)
	return frame(w, h, lw, title, left, right)
}

func (v *tagsView) Hints(a *App) []string {
	return []string{"j/k: move", "l: open", "h: back"}
}

func (v *tagsView) Key(a *App, k string) {
	if v.c.move(k, len(v.rows), page(a)) {
		return
	}
	switch k {
	case "h", "left", "esc":
		a.pop()
	case "l", "right", "enter":
		if v.c.sel < len(v.rows) {
			t := v.rows[v.c.sel].tag
			name := "#" + t
			if t == "" {
				name = "untagged"
			}
			a.push(newList(a, name, tagPred(t)))
		}
	}
}
