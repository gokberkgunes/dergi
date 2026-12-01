package ui

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"raf/internal/lib"
	"raf/internal/meta"
	"raf/internal/term"
)

// guess is what raf knows of a new pdf: a guess from the pdf at once,
// then Crossref's data when the pdf has a DOI. The inbox and the add
// screen share it, so a file is asked about once.
type guess struct {
	p     *lib.Paper // the paper the pdf will be
	page  string     // the text of its first pages
	from  string     // where its data came from
	bad   bool       // from is a problem
	fetch chan fetched
}

type fetched struct {
	p    lib.Paper
	err  error
	from string // where it came from
}

// guessOf is the guess of a pdf, made the first time it is asked for. A
// "doi:" item has no pdf: its data is all Crossref's.
func (a *App) guessOf(f string) *guess {
	if g := a.guesses[f]; g != nil {
		return g
	}
	if doi, ok := strings.CutPrefix(f, "doi:"); ok {
		g := &guess{p: &lib.Paper{DOI: doi, Title: doi}}
		g.ask(g.p)
		a.guesses[f] = g
		return g
	}
	p, page := meta.Guess(f)
	p.PDF = f // for the card, until it is added
	g := &guess{p: &p, page: page, from: "guessed from the PDF"}
	var err error
	if p.Hash, err = lib.HashFile(f); err != nil {
		g.from, g.bad = err.Error(), true
	}
	g.ask(&p)
	a.guesses[f] = g
	return g
}

// ask asks in the background about a paper: Crossref by its DOI, else
// arXiv by its id.
func (g *guess) ask(p *lib.Paper) {
	doi, id := p.DOI, p.Arxiv
	if doi == "" && id == "" {
		return
	}
	ch := make(chan fetched, 1)
	g.fetch, g.from, g.bad = ch, "asking Crossref…", false
	if doi == "" {
		g.from = "asking arXiv…"
	}
	go func() {
		var r fetched
		if doi != "" {
			r.p, r.err = meta.Crossref(context.Background(), doi)
		} else {
			r.p, r.err = meta.Arxiv(context.Background(), id)
		}
		r.from = map[bool]string{true: "from Crossref", false: "from arXiv"}[doi != ""]
		ch <- r
	}()
}

// poll takes Crossref's answer if it came, and keeps the screen ticking
// until it does. A title that is not on the pdf means the DOI was another
// paper's (a citation): then the guess stays.
func (g *guess) poll(a *App) {
	if g.fetch == nil {
		return
	}
	var r fetched
	select {
	case r = <-g.fetch:
	default:
		a.busy = true
		return
	}
	g.fetch = nil
	switch {
	case r.err != nil && g.p.PDF == "":
		g.from, g.bad = r.err.Error(), true
	case r.err != nil:
		g.from, g.bad = r.err.Error()+": guessed from the PDF", true
	case g.page != "" && !meta.OnPage(r.p.Title, g.page):
		g.from, g.bad = "the title it gives is not on the PDF: guessed", true
		g.p.DOI = ""
	default:
		q := r.p
		q.PDF, q.Tags, q.Hash = g.p.PDF, g.p.Tags, g.p.Hash
		q.Arxiv = cmp.Or(q.Arxiv, g.p.Arxiv)
		g.p, g.from = &q, r.from
	}
}

// sameAs is the paper in the library that p is: the one with its pdf
// (by hash), else its DOI, else its title.
func (a *App) sameAs(p *lib.Paper) (*lib.Paper, string) {
	doi, title := strings.ToLower(p.DOI), lib.TitleKey(p.Title)
	var byDOI, byTitle *lib.Paper
	for _, q := range a.papers {
		switch {
		case p.Hash != "" && q.Hash == p.Hash:
			return q, "same file"
		case doi != "" && strings.ToLower(q.DOI) == doi:
			byDOI = q
		case len(title) > 10 && lib.TitleKey(q.Title) == title:
			byTitle = q
		}
	}
	switch {
	case byDOI != nil:
		return byDOI, "same DOI"
	case byTitle != nil:
		return byTitle, "same title"
	}
	return nil, ""
}

// addView brings new pdfs in, one at a time: on the left the file, the
// name it gets and where its data came from; on the right the card it
// will be.
type addView struct {
	files []string // pdfs, "doi:" items, and links to download first
	i     int
	g     *guess
	dl    *download // the current link coming down
	added int
}

// download is a link being downloaded for the add screen.
type download struct {
	link string
	got  atomic.Int64
	done chan downloaded
}

type downloaded struct {
	path string
	err  error
}

// fetchLink downloads a link (arXiv or a pdf) into the downloads folder.
func (a *App) fetchLink(link string) *download {
	d := &download{link: link, done: make(chan downloaded, 1)}
	go func() {
		var r downloaded
		if r.err = os.MkdirAll(a.dlDir(), 0o755); r.err == nil {
			r.path, r.err = meta.Download(context.Background(), link, a.dlDir(), &d.got)
		}
		d.done <- r
	}()
	return d
}

// dlDir is where links are downloaded to, before they are added (moved).
func (a *App) dlDir() string { return filepath.Join(os.TempDir(), "raf-downloads") }

func newAdd(a *App, files []string) *addView {
	v := &addView{files: files}
	v.load(a)
	return v
}

// load shows the current item. A link is downloaded first.
func (v *addView) load(a *App) {
	f := v.files[v.i]
	v.dl = nil
	if strings.HasPrefix(f, "arxiv:") || strings.Contains(f, "://") {
		v.dl = a.fetchLink(f)
		id, _ := strings.CutPrefix(f, "arxiv:")
		if id == f {
			id = ""
		}
		v.g = &guess{p: &lib.Paper{Title: f, Arxiv: id}, from: "downloading…"}
		return
	}
	v.g = a.guessOf(f)
}

// pollDownload takes the downloaded file, and goes on with it like any pdf.
func (v *addView) pollDownload(a *App) {
	if v.dl == nil {
		return
	}
	select {
	case r := <-v.dl.done:
		id := v.g.p.Arxiv
		v.dl = nil
		if r.err != nil {
			v.g = &guess{p: v.g.p, from: r.err.Error(), bad: true}
			return
		}
		v.files[v.i] = r.path
		v.g = a.guessOf(r.path)
		if id != "" && v.g.p.Arxiv == "" && v.g.p.DOI == "" && v.g.fetch == nil {
			v.g.p.Arxiv = id
			v.g.ask(v.g.p)
		}
	default:
		a.busy = true
	}
}

// noFile reports whether the current item has no pdf to add: a DOI, or a
// download that failed or still runs.
func (v *addView) noFile() bool { return v.g.p.PDF == "" }

// move reports whether adding moves the file (else copies it).
func (v *addView) move(a *App) bool {
	f := v.files[v.i]
	switch {
	case strings.HasPrefix(f, a.dlDir()+"/"):
		return true // a download: nothing to keep
	case a.cfg.AddMode == "move":
		return true
	case a.cfg.AddMode == "auto":
		return a.inInbox(f)
	}
	return false
}

func (v *addView) Draw(a *App, w, h int) []term.Line {
	v.pollDownload(a)
	v.g.poll(a)
	lw := listWidth(w)
	f := v.files[v.i]
	title := term.Line{{Text: "add", St: sBold}}
	if len(v.files) > 1 {
		title = append(title, term.Seg{Text: fmt.Sprintf(" %d/%d", v.i+1, len(v.files)), St: sDim})
	}
	does := "copies it in"
	switch {
	case a.cfg.AddMode == "ask":
		does = "a copies it in, m moves it"
	case v.move(a):
		does = "moves it in"
	}
	var left []term.Line
	row := func(k, val string, st term.Style) {
		for i, ln := range wrap(val, lw-8) {
			if i > 0 {
				k = ""
			}
			left = append(left, term.Line{{Text: " " + pad(k, 6), St: sDim}, {Text: ln, St: st}})
		}
	}
	switch {
	case v.dl != nil:
		row("link", v.dl.link, term.Plain)
		row("", fmt.Sprintf("downloading %.1f MB", float64(v.dl.got.Load())/1e6), sDim)
	case strings.HasPrefix(f, "doi:"):
		row("doi", strings.TrimPrefix(f, "doi:"), term.Plain)
		row("", "no PDF yet: listed with !", sDim)
	case v.noFile():
		row("link", f, term.Plain)
	default:
		row("file", filepath.Base(f), term.Plain)
		row("in", tilde(filepath.Dir(f)), sDim)
	}
	left = append(left, nil)
	same, why := a.sameAs(v.g.p)
	switch {
	case v.noFile() && v.g.bad:
		row("", v.g.from, sRed)
	case v.dl != nil:
	case same != nil && v.noFile():
		row("", fmt.Sprintf("already in raf as %s (%s)", same.Name, why), sRed)
	case same != nil && same.PDF != "":
		row("", fmt.Sprintf("already in raf as %s (%s), with another PDF", same.Name, why), sRed)
	case same != nil:
		row("", fmt.Sprintf("%s has no PDF yet (%s): a gives it this one", same.Name, why), sYellow)
		row("does", does, term.Plain)
	default:
		row("name", a.lib.FreeName(lib.FileName(v.g.p)), sBold)
		if !v.noFile() {
			row("does", does, term.Plain)
		}
		st := term.Plain
		if v.g.bad {
			st = sYellow
		}
		row("data", v.g.from, st)
		if v.g.p.DOI != "" && !strings.HasPrefix(f, "doi:") {
			row("doi", v.g.p.DOI, sDim)
		}
		if v.g.p.Arxiv != "" {
			row("arxiv", v.g.p.Arxiv, sDim)
		}
	}
	card := v.g.p
	if same != nil {
		card = same // what the pdf joins
	}
	right := a.card(card, rightWidth(w, lw), paneRows(h), nil)
	return frame(w, h, lw, title, left, right)
}

// blocked reports whether the item cannot be added: in the library
// already, or still coming, or failed to come.
func (v *addView) blocked(a *App) bool {
	same, _ := a.sameAs(v.g.p)
	if v.noFile() {
		return v.dl != nil || v.g.fetch != nil || v.g.bad || same != nil
	}
	return same != nil && same.PDF != ""
}

func (v *addView) Hints(a *App) []string {
	if v.blocked(a) && v.noFile() {
		return []string{"esc: skip", "h: stop"}
	}
	if v.blocked(a) {
		return []string{"esc: skip", "d: trash the file", "l: look", "h: stop"}
	}
	if v.noFile() {
		return []string{"a: add", "t: tags", "e: edit", "f: fetch", "esc: skip", "h: stop"}
	}
	add := []string{"a: add"}
	if same, _ := a.sameAs(v.g.p); same != nil {
		add = []string{"a: attach"}
	}
	if a.cfg.AddMode == "ask" {
		add = []string{"a: copy", "m: move"}
	}
	return append(add, "t: tags", "e: edit", "f: fetch", "l: look", "esc: skip", "h: stop")
}

func (v *addView) Key(a *App, k string) {
	f := v.files[v.i]
	switch k {
	case "esc":
		v.drop(a)
		v.next(a)
		return
	case "h", "left":
		v.drop(a)
		v.stop(a)
		return
	case "l", "right":
		if v.noFile() {
			return
		}
		if err := a.launch(f); err != nil {
			a.fail(err)
		}
		return
	}
	if v.blocked(a) {
		if k == "d" && !v.noFile() { // a second copy of a paper: throw it away
			a.ask("trash "+filepath.Base(f)+"?", func() {
				if err := lib.TrashFile(f); err != nil {
					a.fail(err)
					return
				}
				a.scan()
				v.next(a)
				a.say("%s in the trash", filepath.Base(f))
			})
		}
		return
	}
	switch k {
	case "a", "enter":
		v.add(a, v.move(a))
	case "m":
		if a.cfg.AddMode == "ask" {
			v.add(a, true)
		}
	case "t":
		text := ""
		if len(v.g.p.Tags) > 0 {
			text = strings.Join(v.g.p.Tags, ", ") + ", "
		}
		a.push(&inputView{label: "tags", text: []rune(text), words: a.allTags, done: func(s string) {
			a.pop()
			v.g.p.Tags = lib.SplitTags(s)
		}})
	case "e":
		v.edit(a)
	case "f":
		if v.g.p.DOI == "" && v.g.p.Arxiv == "" {
			a.fail(fmt.Errorf("no DOI: put one in with e"))
			return
		}
		v.g.ask(v.g.p)
	}
}

// add puts the paper in the library, then shows the next file.
func (v *addView) add(a *App, move bool) {
	p := *v.g.p
	same, _ := a.sameAs(&p)
	var err error
	if same != nil {
		p = *same
		err = a.lib.Attach(same, v.files[v.i], move)
	} else {
		err = a.lib.Add(&p, p.PDF, move) // a DOI item has none
	}
	if err != nil {
		a.fail(err)
		return
	}
	delete(a.guesses, v.files[v.i])
	a.addedFrom[v.files[v.i]] = true
	v.added++
	a.scan()
	msg := fmt.Sprintf("added %s", p.Name)
	if same != nil {
		msg = p.Name + " has its PDF now"
	}
	v.next(a)
	if !a.msgErr {
		a.say("%s", msg)
	}
}

// drop removes a download that was not added: nothing else wants it.
func (v *addView) drop(a *App) {
	if f := v.files[v.i]; strings.HasPrefix(f, a.dlDir()+"/") {
		os.Remove(f)
		delete(a.guesses, f)
	}
}

// next shows the next file, or ends.
func (v *addView) next(a *App) {
	if v.i+1 >= len(v.files) {
		v.stop(a)
		return
	}
	v.i++
	v.load(a)
}

func (v *addView) stop(a *App) {
	a.pop()
	if len(v.files) > 1 {
		a.say("%d of %d added", v.added, len(v.files))
	}
}

// edit opens the paper-to-be as a .raf in $EDITOR, to fix the guess. A
// new DOI is asked about.
func (v *addView) edit(a *App) {
	dir, err := os.MkdirTemp("", "raf-add-")
	if err != nil {
		a.fail(err)
		return
	}
	defer os.RemoveAll(dir)
	tl := &lib.Library{Root: dir}
	q := *v.g.p
	q.Name = "new"
	if err := tl.Init(); err == nil {
		err = tl.Save(&q)
	}
	if err != nil {
		a.fail(err)
		return
	}
	a.edit(tl.RafPath("new"))
	p, err := tl.Load("new")
	if p == nil {
		a.fail(err)
		return
	}
	if err != nil {
		a.fail(err)
	}
	p.Name, p.PDF, p.Hash = "", v.g.p.PDF, v.g.p.Hash
	doi := v.g.p.DOI
	v.g.p, v.g.from, v.g.bad = p, "edited", false
	if p.DOI != doi {
		v.g.ask(p)
	}
}

// fetchJob is papers in the library being asked of Crossref, one after
// another in the background.
type fetchJob struct {
	ch   chan fetchedFor
	left int
}

type fetchedFor struct {
	p   *lib.Paper
	got lib.Paper
	err error
}

// fetchData asks Crossref for papers' data by their DOI, or the DOI found
// on their pdf. What comes back fills in the title, authors, year, venue
// and abstract; R then renames the files to match.
func (a *App) fetchData(ps []*lib.Paper) {
	if a.fetch != nil {
		a.fail(fmt.Errorf("still asking Crossref about %d", a.fetch.left))
		return
	}
	job := &fetchJob{ch: make(chan fetchedFor, len(ps)), left: len(ps)}
	a.fetch = job
	a.say("asking Crossref…")
	go func() {
		for _, p := range ps {
			doi, page := p.DOI, ""
			if p.PDF != "" {
				var g lib.Paper
				g, page = meta.Guess(p.PDF)
				if doi == "" {
					doi = g.DOI
				}
			}
			r := fetchedFor{p: p}
			switch {
			case doi == "":
				r.err = fmt.Errorf("no DOI for %s: put one in with e", p.Name)
			default:
				r.got, r.err = meta.Crossref(context.Background(), doi)
				if r.err == nil && page != "" && !meta.OnPage(r.got.Title, page) {
					r.err = fmt.Errorf("Crossref's title for %s is not on its PDF: left as it is", doi)
				}
			}
			job.ch <- r
		}
	}()
}

// pollFetch takes in what Crossref answered so far.
func (a *App) pollFetch() {
	job := a.fetch
	if job == nil {
		return
	}
	a.busy = true
	for {
		select {
		case r := <-job.ch:
			job.left--
			if job.left == 0 {
				a.fetch = nil
			}
			if r.err != nil {
				a.fail(r.err)
				continue
			}
			p, g := r.p, r.got
			p.Title, p.Authors, p.DOI = g.Title, g.Authors, g.DOI
			p.Year = cmp.Or(g.Year, p.Year)
			p.Venue = cmp.Or(g.Venue, p.Venue)
			p.Abstract = cmp.Or(g.Abstract, p.Abstract)
			if a.save([]*lib.Paper{p}, "title", "authors", "year", "venue", "doi", "abstract") {
				msg := "from Crossref: " + trunc(p.Title, 50)
				if lib.FileName(p) != p.Name && !strings.HasPrefix(p.Name, lib.FileName(p)+"-") {
					msg += ". R renames the files"
				}
				a.say("%s", msg)
			}
		default:
			return
		}
	}
}
