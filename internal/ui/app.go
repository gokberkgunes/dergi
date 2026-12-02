// Package ui is the raf TUI.
package ui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"raf/internal/config"
	"raf/internal/lib"
	"raf/internal/meta"
	"raf/internal/term"
	"raf/internal/viewer"
	"raf/internal/zotero"
)

// The colors and styles of the theme in use; setTheme sets them.
var (
	cRed  = term.Idx(1)
	cSel  = term.Idx(238) // selection bar
	cMark = term.Idx(97)  // marked (space) paper

	sBold   = term.Style{Bold: true}
	sDim    = term.Style{Dim: true}
	sRed    = term.Style{FG: cRed, Bold: true}
	sYellow = term.Style{FG: term.Idx(3)}
	sBorder = term.Plain
)

// View is one screen.
type View interface {
	Draw(a *App, w, h int) []term.Line
	Key(a *App, k string)
}

// App is the running program.
type App struct {
	t       *term.Term
	cfg     config.Config
	cfgPath string
	cfgSeen time.Time // config file time at the last read
	lib     *lib.Library
	papers  []*lib.Paper
	views   []View
	msg     string
	msgErr  bool
	quit    bool
	gen     int // bumped when papers change, so views know to refresh

	start  time.Time
	now    float64       // seconds since start: the clock of the effects
	fx     bool          // effects on, for this frame
	next   time.Duration // when the soonest effect drawn this frame changes; 0 for none
	busy   bool          // work runs in the background: draw again soon
	juice  juice         // flashes, bursts and pops going on
	notes  map[string]notesHead
	recent map[string]time.Time // papers opened this run: newest sorts first
	opener []string             // the auto opener, found once

	zotDir string // the Zotero data folder, "" for none
	zot    *zotero.Data
	zotErr error

	ft            *textIndex // pdf text for ?, made on the first ?
	snipKey, snip string     // the last ? snippet shown on a card

	inbox   []string          // new pdfs in the inbox folders
	guesses map[string]*guess // what new pdfs are, by path
	onKey   func(k string)    // gets the next key: the answer to a question asked
	sortBy  byte              // how lists sort, picked with z: o, a, y, t, r, i
	fetch   *fetchJob         // papers being asked of Crossref
	msgAsk  bool              // the bottom line asks a question

	places map[string]viewer.Place       // where you are in each paper, by name
	lights map[string][]viewer.Highlight // sioyek highlights, by name

	fnd       *finder         // Find, running or done
	addedFrom map[string]bool // pdfs added this run, gone from Find

	sixel     bool     // the terminal draws sixel images: cards show page 1
	th        *thumbs  // page 1 of pdfs, as images
	img, want *picture // the image on the screen, and the one this frame wants
}

// Run starts the TUI. Pdfs given open the add screen, a folder the
// picker.
func Run(args []string) error {
	files, dir, err := checkArgs(args)
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	cfgDir := os.Getenv("XDG_CONFIG_HOME")
	if cfgDir == "" {
		cfgDir = filepath.Join(home, ".config")
	}
	a := &App{cfgPath: filepath.Join(cfgDir, "raf", "config"), start: time.Now(),
		notes: map[string]notesHead{}, recent: map[string]time.Time{}, guesses: map[string]*guess{}, addedFrom: map[string]bool{}}
	a.cfg, err = config.Load(a.cfgPath)
	setTheme(a.cfg.Theme)
	if fi, err := os.Stat(a.cfgPath); err == nil {
		a.cfgSeen = fi.ModTime()
	}
	if err != nil {
		return err // before the TUI starts, so it prints plainly
	}
	a.lib = &lib.Library{Root: expand(home, a.cfg.Library), Guess: func(pdf string) lib.Paper {
		p, _ := meta.Guess(pdf)
		return p
	}}
	a.zotDir = zotero.Find(home)
	if err := a.lib.Init(); err != nil {
		return err
	}

	a.t, err = term.Open()
	if err != nil {
		return err
	}
	defer a.t.Close()

	a.views = []View{&menuView{}}
	a.scan()
	a.startFind()
	switch {
	case dir != "":
		a.pickFolder(dir)
	case len(files) > 0:
		a.push(newAdd(a, files))
	}
	for !a.quit && len(a.views) > 0 {
		c := a.conf()
		a.now = time.Since(a.start).Seconds()
		a.fx, a.next, a.busy = c.Effects, 0, false
		a.pollFetch()
		h := a.t.H - 1
		if l, ok := a.top().(lister); ok {
			l.cur().n = 0 // set again by the draw, if it shows a list
		}
		lines := a.top().Draw(a, a.t.W, h)
		if len(lines) > h {
			lines = lines[:h]
		}
		for len(lines) < h {
			lines = append(lines, nil)
		}
		st := sDim
		msg := a.msg
		switch dt := a.now - a.juice.pop; {
		case a.juice.pop > 0 && dt < popChip: // a chip, then colored text
			st, msg = term.Style{FG: cInk, BG: a.juice.popColor, Bold: true}, " "+a.msg+" "
			a.wake(tick)
		case a.juice.pop > 0 && dt < popFor:
			st, msg = term.Style{FG: a.juice.popColor, Bold: true}, " "+a.msg
			a.wake(tick)
		case a.msgAsk:
			st = term.Style{FG: cGold, Bold: true}
		case a.msgErr:
			st = sRed
		}
		bottom := term.Text(msg, st)
		right := status(a, a.top())
		if hv, ok := a.top().(hinter); ok && a.msg == "" && c.Hints {
			hs := hv.Hints(a) // as many as fit, first ones first
			for len(hs) > 1 && width(hintLine(hs))+width(right)+1 > a.t.W {
				hs = hs[:len(hs)-1]
			}
			bottom = hintLine(hs)
		}
		lines = append(lines, spread(bottom, right, a.t.W))
		paint(lines)
		a.placeImage(a.t.Draw(lines, cur.bg))

		var wait time.Duration
		if a.next > 0 && !unfocused {
			wait = max(a.next, time.Second/50)
		}
		if a.busy && (wait == 0 || wait > time.Second/20) {
			wait = time.Second / 20
		}
		k := a.t.Next(wait)
		a.now = time.Since(a.start).Seconds() // effects a key starts start now, not at the last frame
		switch k {
		case "", "tick":
			continue
		case "focus-in", "focus-out":
			unfocused = k == "focus-out"
			continue
		}
		if da, ok := strings.CutPrefix(k, "da:"); ok { // the terminal says what it can do
			a.sixel = sixelIn(da)
			continue
		}
		if c, ok := strings.CutPrefix(k, "cell:"); ok && a.t.CellW == 0 {
			h, w, _ := strings.Cut(c, ";")
			a.t.CellH, _ = strconv.Atoi(h)
			a.t.CellW, _ = strconv.Atoi(w)
			continue
		}
		a.msg, a.msgErr, a.msgAsk, a.juice.pop = "", false, false, 0
		if f := a.onKey; f != nil && k != "ctrl-c" {
			a.onKey = nil
			f(k)
			continue
		}
		t, ok := a.top().(typer)
		typing := ok && t.Typing()
		switch {
		case k == "ctrl-c", k == "q" && !typing:
			return nil
		case k == "ctrl-r" && !typing:
			a.scan()
			a.startFind()
			if !a.msgErr && a.onKey == nil {
				a.say("%d papers", len(a.papers))
			}
		default:
			a.top().Key(a, k)
		}
	}
	return nil
}

// homeDir is the home folder, or "".
func homeDir() string {
	h, _ := os.UserHomeDir()
	return h
}

// expand turns a leading ~/ into home.
func expand(home, p string) string {
	if p == "~" {
		return home
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return filepath.Join(home, rest)
	}
	return p
}

func (a *App) top() View   { return a.views[len(a.views)-1] }
func (a *App) push(v View) { a.views = append(a.views, v) }
func (a *App) pop() {
	if len(a.views) > 1 {
		a.views = a.views[:len(a.views)-1]
	}
}

func (a *App) say(f string, args ...any) {
	a.msg, a.msgErr, a.juice.pop = fmt.Sprintf(f, args...), false, 0
}

// ask asks a yes or no question on the bottom line; y runs f.
func (a *App) ask(q string, f func()) {
	a.askYN(q, func(yes bool) {
		if yes {
			f()
		}
	})
}

// askYN asks a yes or no question; f gets the answer.
func (a *App) askYN(q string, f func(yes bool)) {
	a.prompt(q+" [y/n]", func(k string) { f(k == "y") })
}

// prompt asks something on the bottom line; f gets the next key.
func (a *App) prompt(q string, f func(k string)) {
	a.msg, a.msgErr, a.msgAsk, a.onKey = q, false, true, f
}

// checkArgs reads raf's arguments: pdfs and links (a DOI, arXiv, a pdf
// to download), or one folder.
func checkArgs(args []string) (files []string, dir string, err error) {
	for _, arg := range args {
		p, _ := filepath.Abs(arg)
		fi, err := os.Stat(p)
		switch {
		case strings.HasPrefix(arg, "-"):
			return nil, "", fmt.Errorf("usage: raf [FILE.pdf | DOI | LINK]... | raf FOLDER")
		case err != nil && meta.Link(arg) != "":
			files = append(files, meta.Link(arg))
		case err != nil:
			return nil, "", fmt.Errorf("not a file, DOI or link: %s", arg)
		case fi.IsDir() && len(args) > 1:
			return nil, "", fmt.Errorf("a folder goes alone: raf %s", arg)
		case fi.IsDir():
			dir = p
		case !isPDF(p):
			return nil, "", fmt.Errorf("not a PDF: %s", arg)
		default:
			files = append(files, p)
		}
	}
	return files, dir, nil
}
func (a *App) fail(err error) { a.msg, a.msgErr = err.Error(), true }

// typer is a view that may be taking text, where q is just a letter.
type typer interface{ Typing() bool }

// conf reads the config again when the file changed, so edits count at
// once. A bad file keeps the last good one.
func (a *App) conf() config.Config {
	fi, err := os.Stat(a.cfgPath)
	if err != nil || fi.ModTime().Equal(a.cfgSeen) {
		return a.cfg
	}
	c, err := config.Load(a.cfgPath)
	if err != nil {
		a.fail(err)
		return a.cfg
	}
	if c.RatingSystem != a.cfg.RatingSystem || c.Sort != a.cfg.Sort {
		a.gen++
	}
	a.cfg, a.cfgSeen = c, fi.ModTime()
	setTheme(c.Theme)
	return c
}

// scan reads the library again.
func (a *App) scan() {
	ps, errs := a.lib.Scan()
	a.papers = ps
	a.inbox = a.newPDFs()
	a.viewers()
	a.gen++
	switch {
	case len(errs) == 1:
		a.fail(errs[0])
	case len(errs) > 1:
		a.fail(fmt.Errorf("%v (and %d more)", errs[0], len(errs)-1))
	}
}

// save writes keys of papers to their .raf files.
func (a *App) save(ps []*lib.Paper, keys ...string) bool {
	a.gen++
	for _, p := range ps {
		if err := a.lib.Save(p, keys...); err != nil {
			a.fail(err)
			return false
		}
	}
	return true
}

// edit opens a file in $EDITOR, then reads the library again.
func (a *App) edit(path string) {
	args := strings.Fields(os.Getenv("EDITOR"))
	if len(args) == 0 {
		args = []string{"vi"}
	}
	cmd := exec.Command(args[0], append(args[1:], path)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := a.t.Suspend(cmd.Run); err != nil {
		a.fail(fmt.Errorf("editor: %v", err))
	}
	a.scan()
}

// editConfig opens the config in $EDITOR. make install writes the
// default one.
func (a *App) editConfig() {
	if err := os.MkdirAll(filepath.Dir(a.cfgPath), 0o700); err != nil {
		a.fail(err)
		return
	}
	a.edit(a.cfgPath)
	if !a.msgErr {
		a.conf()
	}
	if !a.msgErr {
		a.say("config saved")
	}
}
