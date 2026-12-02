package ui

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"raf/internal/config"
	"raf/internal/lib"
	"raf/internal/term"
)

// listView is a list of papers on the left and the selected one's card
// on the right.
type listView struct {
	title  string
	pred   func(p *lib.Paper) bool
	c      cursor
	items  []*lib.Paper
	gen    int             // App.gen this list was made at
	marks  map[string]bool // marked papers, by name
	query  string          // after /: filter words
	text   string          // after ?: words inside the pdfs
	typing byte            // '/' or '?' while typing one, else 0
	tver   int64           // full text version the list was made at
}

func newList(a *App, title string, pred func(p *lib.Paper) bool) *listView {
	v := &listView{title: title, pred: pred, marks: map[string]bool{}}
	v.refresh(a)
	return v
}

func (v *listView) cur() *cursor { return &v.c }
func (v *listView) Typing() bool { return v.typing != 0 }

// refresh makes the list again. The cursor stays on the same paper if it
// is still listed; if not, on the same row.
func (v *listView) refresh(a *App) {
	keep := ""
	if v.c.sel < len(v.items) {
		keep = v.items[v.c.sel].Name
	}
	v.items = a.pick(v.pred, v.query, v.text)
	if v.typing != 0 {
		v.c.sel, keep = 0, "" // while typing, the best match is on top
	}
	if a.ft != nil {
		v.tver = a.ft.ver.Load()
	}
	for i, p := range v.items {
		if p.Name == keep {
			v.c.sel = i
		}
	}
	listed := map[string]bool{}
	for _, p := range v.items {
		listed[p.Name] = true
	}
	for n := range v.marks {
		if !listed[n] {
			delete(v.marks, n)
		}
	}
	v.gen = a.gen
}

func (v *listView) marked() int { return len(v.marks) }

// targets are the marked papers, or the selected one.
func (v *listView) targets() []*lib.Paper {
	var out []*lib.Paper
	for _, p := range v.items {
		if v.marks[p.Name] {
			out = append(out, p)
		}
	}
	if len(out) == 0 && v.c.sel < len(v.items) {
		out = append(out, v.items[v.c.sel])
	}
	return out
}

// sortKeys are the z keys of the config's sort words.
var sortKeys = map[string]byte{"opened": 'o', "added": 'a', "year": 'y', "title": 't', "rating": 'r', "tier": 'i'}

// order is how lists sort now: z's pick, else the config's.
func (a *App) order() byte {
	key := a.sortBy
	if key == 0 {
		key = sortKeys[a.cfg.Sort]
	}
	if key == 'r' || key == 'i' {
		if a.cfg.RatingSystem.Numeric() {
			return 'r'
		}
		return 'i'
	}
	return key
}

// pick is the papers that pred keeps, that match the / query, and whose
// pdfs hold every word of text. Sorted: most hits first when there is
// text, then as z picked (added, year, title, rating, tier), then last
// opened, then last added.
func (a *App) pick(pred func(p *lib.Paper) bool, query, text string) []*lib.Paper {
	ws := parseQuery(query)
	tw := strings.Fields(searchable(text))
	hits := map[*lib.Paper]int{}
	var out []*lib.Paper
	for _, p := range a.papers {
		if !pred(p) || !matches(p, ws, a.cfg.RatingSystem, func() string { return strings.Join(a.notesOf(p), "\n") }) {
			continue
		}
		if len(tw) > 0 {
			if hits[p] = a.hits(p, tw); hits[p] == 0 {
				continue
			}
		}
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool {
		x, y := out[i], out[j]
		if hits[x] != hits[y] {
			return hits[x] > hits[y]
		}
		switch a.order() {
		case 'a':
			if x.Added != y.Added {
				return x.Added > y.Added
			}
		case 'y':
			if x.Year != y.Year {
				return x.Year > y.Year
			}
		case 't':
			return strings.ToLower(x.Title) < strings.ToLower(y.Title)
		case 'r':
			if x.Rating != y.Rating {
				return x.Rating > y.Rating
			}
		case 'i':
			if x.Tier != y.Tier {
				return x.Tier > y.Tier
			}
		}
		if lx, ly := x.LastOpened(), y.LastOpened(); lx != ly {
			return lx > ly
		}
		if tx, ty := a.recent[x.Name], a.recent[y.Name]; !tx.Equal(ty) {
			return tx.After(ty)
		}
		if x.Added != y.Added {
			return x.Added > y.Added
		}
		return strings.ToLower(x.Title) < strings.ToLower(y.Title)
	})
	return out
}

// paperLine is one row: mark, status, star, year, first author, title.
func (a *App) paperLine(p *lib.Paper, w int, marked bool) (l term.Line) {
	mark := term.Seg{Text: " "}
	if marked {
		mark.St.BG = cMark
	}
	defer a.flashRow(p, &l)
	l = term.Line{mark, a.statusMark(p), starMark(p), {Text: " "}}
	if p.Lineage {
		l = append(l, term.Seg{Text: "L ", St: term.Style{FG: cLineage}})
	}
	if w >= 40 {
		l = append(l, term.Seg{Text: pad(p.Year, 4) + " ", St: sDim})
		au := 12
		if w < 60 {
			au = 9
		}
		l = append(l, term.Seg{Text: pad(p.FirstAuthor(), au) + " "})
	}
	pl, ok := a.places[p.Name]
	if !ok || p.Status != lib.Reading || w < 40 {
		return append(l, a.title(p, trunc(p.Title, w-width(l)), term.Plain, 0)...)
	}
	l = append(l, a.title(p, pad(trunc(p.Title, w-width(l)-6), w-width(l)-6), term.Plain, 0)...)
	return append(append(l, term.Seg{Text: " "}), progress(pl.At, 5)...)
}

// flashRow lights a row up gold for a moment after its paper was read.
func (a *App) flashRow(p *lib.Paper, l *term.Line) {
	dt, ok := a.since(a.juice.flash, p.Name, flashFor)
	if !ok {
		return
	}
	k := dt / flashFor
	for i := range *l {
		s := &(*l)[i]
		s.St.BG = blend(rgbOf(cGold), rgbOf(cur.sel), k)
		if k < 0.5 {
			s.St.FG = cInk
		}
	}
}

// statusMark: ○ unread, ◆ reading (in its tier color), ✓ read, ! no pdf.
func (a *App) statusMark(p *lib.Paper) term.Seg {
	switch {
	case p.PDF == "":
		return term.Seg{Text: "!", St: sRed}
	case p.Status == lib.Reading:
		return term.Seg{Text: "◆", St: term.Style{FG: a.paperColor(p), Bold: true}}
	case p.Status == lib.Read:
		return term.Seg{Text: "✓", St: term.Style{FG: cTeal}}
	}
	return term.Seg{Text: "○", St: sDim}
}

func starMark(p *lib.Paper) term.Seg {
	if p.Star {
		return term.Seg{Text: "★", St: term.Style{FG: cGold}}
	}
	return term.Seg{Text: " "}
}

// paperRows is a list of papers without a cursor, for previews.
func (a *App) paperRows(ps []*lib.Paper, w, rows int) []term.Line {
	if len(ps) == 0 {
		return []term.Line{term.Text(" none", sDim)}
	}
	var out []term.Line
	for i := 0; i < len(ps) && i < rows; i++ {
		out = append(out, a.paperLine(ps[i], w, false))
	}
	return out
}

func (v *listView) Draw(a *App, w, h int) []term.Line {
	if v.gen != a.gen || v.text != "" && a.ft != nil && a.ft.ver.Load() != v.tver {
		v.refresh(a)
	}
	if v.text != "" && a.ft.busy() {
		a.busy = true // pdfs still being read: the list grows as they come
	}
	lw := listWidth(w)
	rows := paneRows(h)
	title := term.Line{{Text: v.title, St: sBold}}
	if len(v.items) == 0 {
		msg := " nothing here"
		if v.query != "" || v.text != "" {
			msg = " nothing matches"
		}
		return frame(w, h, lw, title, []term.Line{term.Text(msg, sDim)}, []term.Line{})
	}
	left := v.c.rows(len(v.items), rows, func(i int) term.Line {
		return a.paperLine(v.items[i], lw, v.marks[v.items[i].Name])
	})
	right := a.thumbCard(v.items[v.c.sel], rightWidth(w, lw), rows, strings.Fields(searchable(v.text)), 1, lw+2)
	return frame(w, h, lw, title, left, right)
}

func (v *listView) Hints(a *App) []string {
	if v.typing == '/' {
		example := "#tag @author y:2012 is:read"
		if a.cfg.RatingSystem.Numeric() {
			example += " r:4"
		} else {
			example += " is:epic"
		}
		return []string{"enter: done", "esc: clear", example}
	}
	if v.typing == '?' {
		return []string{"enter: done", "esc: clear", "words inside the PDFs"}
	}
	rating := "+/-: tier"
	if a.cfg.RatingSystem.Numeric() {
		rating = "1-5: " + string(a.cfg.RatingSystem)
	}
	return []string{"l: open", "r: status", "s: star", "L: lineage", rating, "t: tags", "n: notes", "e: edit",
		"/: filter", "?: full text", "z: sort", "f: fetch", "R: rename", "d: trash", "y: copy path", "p: paste"}
}

// typeQuery handles keys while typing after / or ?. The list filters live.
func (v *listView) typeQuery(a *App, k string) {
	q := &v.query
	if v.typing == '?' {
		q = &v.text
	}
	switch {
	case k == "enter":
		v.typing = 0
		return
	case k == "esc":
		v.typing, *q = 0, ""
	case k == "backspace":
		if r := []rune(*q); len(r) > 0 {
			*q = string(r[:len(r)-1])
		}
	case k == "ctrl-u":
		*q = ""
	case utf8.RuneCountInString(k) == 1:
		*q += k
	default:
		return
	}
	v.refresh(a)
}

// search starts typing a / or ? query.
func (v *listView) search(a *App, sign byte) {
	if sign == '?' {
		if _, err := a.fullText(); err != nil {
			a.fail(err)
			return
		}
		v.text = ""
	} else {
		v.query = ""
	}
	v.typing = sign
	v.refresh(a)
}

func (v *listView) Key(a *App, k string) {
	if v.typing != 0 {
		v.typeQuery(a, k)
		return
	}
	if v.c.move(k, len(v.items), page(a)) {
		return
	}
	switch k {
	case "esc":
		if v.query != "" || v.text != "" {
			v.query, v.text = "", ""
			v.refresh(a)
			return
		}
		a.pop()
		return
	case "h", "left":
		a.pop()
		return
	case "/", "?":
		v.search(a, k[0])
		return
	case "p":
		a.paste()
		return
	case "z":
		key, label := "i", "tier"
		if a.cfg.RatingSystem.Numeric() {
			key, label = "r", string(a.cfg.RatingSystem)
		}
		a.prompt("sort by: o opened  a added  y year  t title  "+key+" "+label, func(k string) {
			names := map[string]string{"o": "last opened", "a": "added", "y": "year", "t": "title", key: label}
			if names[k] == "" {
				return
			}
			a.sortBy = k[0]
			a.gen++ // every list sorts again
			a.say("sorted by %s", names[k])
		})
		return
	}
	if len(v.items) == 0 {
		return
	}
	p := v.items[v.c.sel]
	ps := v.targets()
	switch k {
	case "l", "right", "enter":
		a.open(p)
	case " ":
		if v.marks[p.Name] {
			delete(v.marks, p.Name)
		} else {
			v.marks[p.Name] = true
		}
		v.c.sel++
		v.c.fix(len(v.items), page(a))
	case "r":
		next := p.Status.Next()
		for _, q := range ps {
			setStatus(q, next)
		}
		if a.save(ps, "status", "finished") {
			a.say("%s%s", count(ps), next)
			if next == lib.Read {
				a.cheer(ps)
			}
		}
	case "s":
		on := false
		for _, q := range ps {
			on = on || !q.Star
		}
		for _, q := range ps {
			q.Star = on
		}
		if a.save(ps, "star") {
			a.say("%s%s", count(ps), map[bool]string{true: "★ starred", false: "unstarred"}[on])
			if on {
				a.begin(&a.juice.shine, ps) // the foil sweeps at once
				a.popUp(cGold)
			}
		}
	case "L":
		on := false
		for _, q := range ps {
			on = on || !q.Lineage
		}
		for _, q := range ps {
			q.Lineage = on
		}
		if a.save(ps, "lineage") {
			label := "lineage marked"
			if !on {
				label = "lineage cleared"
			}
			a.say("%s%s", count(ps), label)
		}
	case "+", "=", "-":
		if a.cfg.RatingSystem.Numeric() {
			return
		}
		var raised []*lib.Paper
		for _, q := range ps {
			switch {
			case k == "-" && q.Tier == lib.Poor:
				q.Lineage = true
			case k == "-":
				q.Tier--
			case q.Tier == lib.Poor && q.Lineage:
				q.Lineage = false
			case q.Tier < lib.Legendary:
				q.Tier++
				raised = append(raised, q)
			}
		}
		if a.save(ps, "tier", "lineage") {
			target := ps[0]
			label := target.Tier.String()
			if target.Lineage {
				label += " · Lineage"
			}
			if len(ps) == 1 {
				a.say("%s", label)
			} else {
				a.say("updated %d papers", len(ps))
			}
			if len(raised) > 0 {
				a.burst(raised)
			}
		}
	case "0", "1", "2", "3", "4", "5":
		if !a.cfg.RatingSystem.Numeric() {
			return
		}
		n := int(k[0] - '0')
		if len(ps) == 1 && p.Rating == n {
			n = 0 // the same number again clears it
		}
		for _, q := range ps {
			q.Rating = n
		}
		if a.save(ps, "rating") {
			label := stars(n)
			if a.cfg.RatingSystem == config.Grade {
				label = grade(n)
			}
			a.say("%s%s", count(ps), label)
		}
	case "t":
		v.tags(a, ps)
	case "e":
		a.edit(a.lib.RafPath(p.Name))
	case "n":
		a.editNotes(p)
	case "R":
		a.rename(ps)
	case "f":
		a.fetchData(ps)
	case "d":
		what := p.Name
		if len(ps) > 1 {
			what = fmt.Sprintf("%d papers", len(ps))
		}
		a.ask("trash "+what+"?", func() {
			for _, q := range ps {
				if err := a.lib.Trash(q); err != nil {
					a.fail(err)
					break
				}
			}
			a.scan()
			if !a.msgErr {
				a.say("%s in the trash", what)
			}
		})
	case "y":
		var paths []string
		for _, q := range ps {
			if q.PDF != "" {
				paths = append(paths, q.PDF)
			}
		}
		if err := a.clipWrite(strings.Join(paths, "\n")); err != nil {
			a.fail(err)
		} else {
			a.say("copied: %s", tilde(strings.Join(paths, " ")))
		}
	}
}

// rename gives papers the name their data makes, after their title or
// authors were fixed. Their pdf, .raf and notes move along.
func (a *App) rename(ps []*lib.Paper) {
	n, last := 0, ""
	for _, p := range ps {
		to := lib.FileName(p)
		if p.Name == to || strings.HasPrefix(p.Name, to+"-") && a.lib.FreeName(to) != to {
			continue // already right (or right with its -2)
		}
		if err := a.lib.Rename(p, a.lib.FreeName(to)); err != nil {
			a.fail(err)
			break
		}
		n, last = n+1, p.Name
	}
	a.scan()
	switch {
	case a.msgErr:
	case n == 0:
		a.say("the name is right already")
	case n == 1:
		a.say("renamed to %s", last)
	default:
		a.say("%d renamed", n)
	}
}

// count is "3 papers: " for several papers, nothing for one.
func count(ps []*lib.Paper) string {
	if len(ps) == 1 {
		return ""
	}
	return fmt.Sprintf("%d papers: ", len(ps))
}

func grade(n int) string {
	if n == 0 {
		return "ungraded"
	}
	return fmt.Sprintf("%d/5", n)
}

func stars(n int) string {
	if n == 0 {
		return "no rating"
	}
	return strings.Repeat("★", n) + strings.Repeat("☆", 5-n)
}

// setStatus also stamps the day a paper is finished.
func setStatus(p *lib.Paper, s lib.Status) {
	p.Status = s
	p.Finished = ""
	if s == lib.Read {
		p.Finished = lib.Today()
	}
}

// tags asks for tags. One paper: its whole tag list. Several: tags to
// add, and -tag to take one off.
func (v *listView) tags(a *App, ps []*lib.Paper) {
	text, label := "", fmt.Sprintf("tags for %d (-tag removes)", len(ps))
	if len(ps) == 1 {
		label = "tags"
		if text = strings.Join(ps[0].Tags, ", "); text != "" {
			text += ", "
		}
	}
	a.push(&inputView{label: label, text: []rune(text), words: a.allTags, done: func(s string) {
		a.pop()
		if len(ps) == 1 {
			ps[0].Tags = lib.SplitTags(s)
		} else {
			for _, t := range lib.SplitTags(s) {
				for _, p := range ps {
					p.Tags = editTags(p.Tags, t)
				}
			}
		}
		if a.save(ps, "tags") {
			a.say("%stags saved", count(ps))
		}
	}})
}

// editTags adds tag, or takes it off when it starts with -.
func editTags(tags []string, tag string) []string {
	name, off := strings.CutPrefix(tag, "-")
	var out []string
	for _, t := range tags {
		if t != name {
			out = append(out, t)
		}
	}
	if !off {
		out = append(out, name)
	}
	return out
}

// allTags is every tag in the library, sorted.
func (a *App) allTags() []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range a.papers {
		for _, t := range p.Tags {
			if !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		}
	}
	sort.Strings(out)
	return out
}

// open opens a paper's pdf. An unread paper becomes reading, and the
// day goes in its log.
func (a *App) open(p *lib.Paper) {
	if p.PDF == "" {
		a.fail(fmt.Errorf("pdf missing: pdf/%s.pdf", p.Name))
		return
	}
	if err := a.launch(p.PDF); err != nil {
		a.fail(err)
		return
	}
	keys := []string{"opened"}
	p.LogOpen(lib.Today())
	if p.Status == lib.Unread {
		p.Status = lib.Reading
		keys = append(keys, "status")
	}
	a.recent[p.Name] = time.Now()
	a.save([]*lib.Paper{p}, keys...)
}
