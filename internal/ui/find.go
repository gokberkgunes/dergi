package ui

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"raf/internal/config"
	"raf/internal/find"
	"raf/internal/lib"
	"raf/internal/meta"
	"raf/internal/term"
)

// finder looks through the [find] folders in the background: first the
// walk, then a look inside each new pdf to tell if it is a paper.
type finder struct {
	mu      sync.Mutex
	files   []*find.File // pdfs not in the library
	walked  bool
	running bool
	looked  int // pdfs looked into, of toLook
	toLook  int
	ver     int // bumped with each change, so screens draw again
}

// startFind walks the [find] folders again, unless a walk is running.
// The last results stay until the new ones are in.
func (a *App) startFind() {
	if a.fnd != nil && a.fnd.isRunning() {
		return
	}
	c := a.cfg
	var roots []string
	for _, r := range c.Find {
		roots = append(roots, realPath(r))
	}
	libRoot := filepath.Clean(a.lib.Root)
	dl := a.dlDir()
	sizes, hashes := map[int64]bool{}, map[string]bool{}
	for _, p := range a.papers {
		if fi, err := os.Stat(p.PDF); err == nil && p.PDF != "" {
			sizes[fi.Size()] = true
		}
		hashes[p.Hash] = p.Hash != ""
	}
	x := &finder{running: true}
	if a.fnd != nil {
		x.files, x.walked = a.fnd.snapshotPtrs(), a.fnd.walked
	}
	a.fnd = x
	cachePath := filepath.Join(cacheDir(), "find")
	go func() {
		skip := func(p string) bool {
			return p == libRoot || strings.HasPrefix(p, libRoot+"/") || p == dl || ignored(c, p)
		}
		var files []*find.File
		for _, f := range find.Walk(roots, skip) {
			if sizes[f.Size] {
				if h, err := lib.HashFile(f.Path); err == nil && hashes[h] {
					continue // in the library already
				}
			}
			files = append(files, f)
		}
		cache := find.LoadCache(cachePath)
		var todo []*find.File
		for _, f := range files {
			if old, ok := cache[f.Path]; ok && old.Size == f.Size && old.Mtime == f.Mtime {
				f.Pages, f.Likely, f.Looked = old.Pages, old.Likely, true
			} else {
				todo = append(todo, f)
			}
		}
		x.mu.Lock()
		x.files, x.walked, x.toLook = files, true, len(todo)
		x.ver++
		x.mu.Unlock()

		ch := make(chan *find.File)
		var wg sync.WaitGroup
		for range runtime.NumCPU() {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for f := range ch {
					pages, text := meta.Peek(f.Path)
					x.mu.Lock()
					f.Pages, f.Likely, f.Looked = pages, find.Likely(pages, text), true
					x.looked++
					x.ver++
					if x.looked%200 == 0 { // so quitting early keeps most of it
						find.SaveCache(cachePath, x.files)
					}
					x.mu.Unlock()
				}
			}()
		}
		for _, f := range todo {
			ch <- f
		}
		close(ch)
		wg.Wait()
		x.mu.Lock()
		find.SaveCache(cachePath, x.files)
		x.running = false
		x.ver++
		x.mu.Unlock()
	}()
}

func (x *finder) isRunning() bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.running
}

func (x *finder) snapshotPtrs() []*find.File {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.files
}

// state is a copy of what the finder knows, safe to read while it runs.
func (x *finder) state() (files []find.File, walked, running bool, looked, toLook, ver int) {
	x.mu.Lock()
	defer x.mu.Unlock()
	files = make([]find.File, len(x.files))
	for i, f := range x.files {
		files[i] = *f
	}
	return files, x.walked, x.running, x.looked, x.toLook, x.ver
}

// found is what Find shows: pdfs not added since and not ignored.
func (a *App) found() []find.File {
	if a.fnd == nil {
		return nil
	}
	fs, _, _, _, _, _ := a.fnd.state()
	out := fs[:0]
	for _, f := range fs {
		if !a.addedFrom[f.Path] && !ignored(a.cfg, f.Path) {
			out = append(out, f)
		}
	}
	return out
}

// findNote says how far Find got, or "" when it is done.
func (a *App) findNote() string {
	if a.fnd == nil {
		return ""
	}
	_, walked, running, looked, toLook, _ := a.fnd.state()
	switch {
	case !walked:
		a.busy = true
		return "looking through folders…"
	case running:
		a.busy = true
		return fmt.Sprintf("looking inside %d/%d", looked, toLook)
	}
	return ""
}

// findRow is a folder with pdfs under it, or one pdf.
type findRow struct {
	name      string // as shown: a/b for a folder with only b in it
	path      string
	dir       bool
	n, likely int // pdfs under it, and the ones that look like papers
	f         find.File
}

// findRows are the rows of a folder in Find: its subfolders with pdfs,
// folders with papers first, then its own pdfs, papers first. The roots
// are the rows of "".
func findRows(roots []string, dir string, files []find.File) []findRow {
	var dirs, pdfs []findRow
	at := map[string]int{}
	add := func(name, path string, f find.File) {
		i, ok := at[path]
		if !ok {
			i = len(dirs)
			at[path] = i
			dirs = append(dirs, findRow{name: name, path: path, dir: true})
		}
		dirs[i].n++
		if f.Likely {
			dirs[i].likely++
		}
	}
	for _, f := range files {
		if dir == "" {
			for _, r := range roots {
				if strings.HasPrefix(f.Path, r+"/") {
					add(tilde(r), r, f)
					break
				}
			}
			continue
		}
		rel, ok := strings.CutPrefix(f.Path, dir+"/")
		if !ok {
			continue
		}
		if first, _, deeper := strings.Cut(rel, "/"); deeper {
			add(first, filepath.Join(dir, first), f)
		} else {
			r := findRow{name: rel, path: f.Path, n: 1, f: f}
			if f.Likely {
				r.likely = 1
			}
			pdfs = append(pdfs, r)
		}
	}
	// A folder with one subfolder and no pdfs of its own shows as a/b.
	for i := range dirs {
		if dir == "" {
			break
		}
		for {
			child, ok := onlyChild(dirs[i].path, files)
			if !ok {
				break
			}
			dirs[i].name += "/" + child
			dirs[i].path = filepath.Join(dirs[i].path, child)
		}
	}
	slices.SortFunc(dirs, func(a, b findRow) int {
		return cmp.Or(cmp.Compare(b.likely, a.likely), cmp.Compare(b.n, a.n), strings.Compare(a.name, b.name))
	})
	slices.SortStableFunc(pdfs, func(a, b findRow) int {
		return cmp.Or(boolCmp(b.f.Likely, a.f.Likely), strings.Compare(a.name, b.name))
	})
	return append(dirs, pdfs...)
}

// onlyChild is the one subfolder of dir, if dir has no pdfs of its own
// and its pdfs are all in that one.
func onlyChild(dir string, files []find.File) (string, bool) {
	child := ""
	for _, f := range files {
		rel, ok := strings.CutPrefix(f.Path, dir+"/")
		if !ok {
			continue
		}
		first, _, deeper := strings.Cut(rel, "/")
		if !deeper || child != "" && first != child {
			return "", false
		}
		child = first
	}
	return child, child != ""
}

func boolCmp(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

// findRoots are the [find] folders, as real paths.
func findRoots(c config.Config) []string {
	var out []string
	for _, r := range c.Find {
		out = append(out, realPath(r))
	}
	return out
}

// findLine draws a row: a folder with its counts (papers gold), or a pdf
// with a gold dot when it looks like a paper.
func findLine(r findRow, w int, marked bool) term.Line {
	mark := term.Seg{Text: " "}
	if marked {
		mark.St.BG = cMark
	}
	if r.dir {
		right := term.Line{{Text: fmt.Sprintf("%d", r.n), St: sDim}, {Text: " "}}
		if r.likely > 0 {
			right = append(term.Line{{Text: fmt.Sprintf("%d", r.likely), St: term.Style{FG: cGold, Bold: true}}, {Text: " / ", St: sDim}}, right...)
		}
		return spread(term.Line{mark, {Text: " " + trunc(r.name+"/", w-width(right)-3), St: sBold}}, right, w)
	}
	dot := term.Seg{Text: "  "}
	if r.f.Likely {
		dot = term.Seg{Text: "● ", St: term.Style{FG: cGold}}
	}
	pages := ""
	if r.f.Pages > 0 {
		pages = fmt.Sprintf("%d p ", r.f.Pages)
	}
	return spread(term.Line{mark, dot, {Text: trunc(r.name, w-12)}}, term.Text(pages, sDim), w)
}

// findItem is the start page item of Find.
func findItem(a *App) menuItem {
	count := ""
	fs := a.found()
	if a.fnd != nil {
		likely := 0
		for _, f := range fs {
			if f.Likely {
				likely++
			}
		}
		count = fmt.Sprintf("%d", len(fs))
		if likely > 0 {
			count = fmt.Sprintf("%d papers", likely)
		}
	}
	return menuItem{
		label: "Find",
		count: count,
		do:    func(a *App) { a.push(&findView{marks: map[string]bool{}}) },
		prev: func(a *App, w, rows int) []term.Line {
			var out []term.Line
			if note := a.findNote(); note != "" {
				out = append(out, term.Text(" "+note, sDim), nil)
			}
			for _, r := range findRows(findRoots(a.cfg), "", fs) {
				out = append(out, findLine(r, w, false))
			}
			if len(out) == 0 {
				out = []term.Line{term.Text(" no PDFs found outside the library", sDim)}
			}
			return out
		},
	}
}

// findView is one folder in Find.
type findView struct {
	dir   string // "" for the roots
	c     cursor
	rows  []findRow
	marks map[string]bool
}

func (v *findView) cur() *cursor { return &v.c }

func (v *findView) Draw(a *App, w, h int) []term.Line {
	v.rows = findRows(findRoots(a.cfg), v.dir, a.found())
	lw := listWidth(w)
	rows := paneRows(h)
	title := term.Line{{Text: "find", St: sBold}}
	if v.dir != "" {
		title = term.Line{{Text: tilde(v.dir), St: sBold}}
	}
	if note := a.findNote(); note != "" {
		title = append(title, term.Seg{Text: " " + note, St: sDim})
	}
	if len(v.rows) == 0 {
		return frame(w, h, lw, title, []term.Line{term.Text(" nothing here", sDim)}, []term.Line{})
	}
	left := v.c.rows(len(v.rows), rows, func(i int) term.Line {
		return findLine(v.rows[i], lw, v.marks[v.rows[i].path])
	})
	r := v.rows[v.c.sel]
	var right []term.Line
	if r.dir {
		for _, s := range findRows(nil, r.path, a.found()) {
			right = append(right, findLine(s, rightWidth(w, lw), false))
		}
	} else {
		g := a.guessOf(r.path)
		g.poll(a)
		right = a.card(g.p, rightWidth(w, lw), rows, nil)
	}
	return frame(w, h, lw, title, left, right)
}

func (v *findView) Hints(a *App) []string {
	return []string{"l: open", "space: mark", "a: add", "i: ignore", "h: back"}
}

// targets are the marked rows, or the selected one.
func (v *findView) targets() []findRow {
	var out []findRow
	for _, r := range v.rows {
		if v.marks[r.path] {
			out = append(out, r)
		}
	}
	if len(out) == 0 && v.c.sel < len(v.rows) {
		out = append(out, v.rows[v.c.sel])
	}
	return out
}

func (v *findView) Key(a *App, k string) {
	if v.c.move(k, len(v.rows), page(a)) {
		return
	}
	switch k {
	case "h", "left", "esc":
		a.pop()
		return
	}
	if v.c.sel >= len(v.rows) {
		return
	}
	r := v.rows[v.c.sel]
	switch k {
	case "l", "right", "enter":
		if r.dir {
			a.push(&findView{dir: r.path, marks: map[string]bool{}})
		} else if err := a.launch(r.path); err != nil {
			a.fail(err)
		}
	case " ":
		v.marks[r.path] = !v.marks[r.path]
		if !v.marks[r.path] {
			delete(v.marks, r.path)
		}
		v.c.sel++
		v.c.fix(len(v.rows), page(a))
	case "a":
		// Pdfs as they are; a folder gives the papers in it.
		var files []string
		for _, t := range v.targets() {
			if !t.dir {
				files = append(files, t.path)
				continue
			}
			for _, f := range a.found() {
				if f.Likely && strings.HasPrefix(f.Path, t.path+"/") {
					files = append(files, f.Path)
				}
			}
		}
		if len(files) == 0 {
			a.fail(fmt.Errorf("no papers in %s: go in with l and pick", r.name))
			return
		}
		v.marks = map[string]bool{}
		a.push(newAdd(a, files))
	case "i":
		ts := v.targets()
		for _, t := range ts {
			p := tildePath(t.path)
			if t.dir {
				p += "/"
			}
			if err := config.SetIgnore(a.cfgPath, p); err != nil {
				a.fail(err)
				return
			}
		}
		v.marks = map[string]bool{}
		a.conf()
		a.say("%d ignored: under [ignore] in the config", len(ts))
	}
}
