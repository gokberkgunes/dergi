package ui

import (
	"bufio"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"raf/internal/config"
	"raf/internal/lib"
	"raf/internal/meta"
	"raf/internal/term"
)

// downloadDir is the XDG download folder: $XDG_DOWNLOAD_DIR, else the one
// in user-dirs.dirs, else ~/Downloads.
func downloadDir() string {
	home := homeDir()
	if d := os.Getenv("XDG_DOWNLOAD_DIR"); d != "" {
		return d
	}
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if cfg == "" {
		cfg = filepath.Join(home, ".config")
	}
	if f, err := os.Open(filepath.Join(cfg, "user-dirs.dirs")); err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			if v, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "XDG_DOWNLOAD_DIR="); ok {
				return strings.ReplaceAll(strings.Trim(v, `"`), "$HOME", home)
			}
		}
	}
	return filepath.Join(home, "Downloads")
}

// realPath turns a config path into a real one: ~/ and $XDG_DOWNLOAD_DIR.
func realPath(p string) string {
	p = os.Expand(p, func(v string) string {
		if v == "XDG_DOWNLOAD_DIR" {
			return downloadDir()
		}
		return os.Getenv(v)
	})
	return filepath.Clean(expand(homeDir(), p))
}

// ignored reports whether a file is in [ignore], itself or a folder over it.
func ignored(c config.Config, f string) bool {
	for _, i := range c.Ignore {
		i = realPath(i)
		if f == i || strings.HasPrefix(f, i+"/") {
			return true
		}
	}
	return false
}

// newPDFs are the pdfs in the inbox folders (top level) that are not in
// the library and not ignored. A file is in the library when a paper has
// its hash; only files with a library pdf's size are hashed.
func (a *App) newPDFs() []string {
	c := a.cfg
	sizes := map[int64]bool{}
	hashes := map[string]bool{}
	for _, p := range a.papers {
		if fi, err := os.Stat(p.PDF); err == nil && p.PDF != "" {
			sizes[fi.Size()] = true
		}
		hashes[p.Hash] = p.Hash != ""
	}
	var out []string
	seen := map[string]bool{}
	for _, d := range c.Inbox {
		d = realPath(d)
		ents, _ := os.ReadDir(d)
		for _, e := range ents {
			f := filepath.Join(d, e.Name())
			if seen[f] || strings.HasPrefix(e.Name(), ".") || !isPDF(f) || ignored(c, f) {
				continue
			}
			seen[f] = true
			fi, err := os.Stat(f)
			if err != nil || !fi.Mode().IsRegular() {
				continue
			}
			if sizes[fi.Size()] {
				if h, err := lib.HashFile(f); err != nil || hashes[h] {
					continue
				}
			}
			out = append(out, f)
		}
	}
	return out
}

func isPDF(f string) bool { return strings.EqualFold(filepath.Ext(f), ".pdf") }

// inInbox reports whether a file sits in an inbox folder.
func (a *App) inInbox(f string) bool {
	for _, d := range a.cfg.Inbox {
		if filepath.Dir(f) == realPath(d) {
			return true
		}
	}
	return false
}

// pdfsIn are the pdfs in a folder and its subfolders, hidden ones left out.
func pdfsIn(dir string) []string {
	var out []string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if p != dir && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() && isPDF(p) {
			out = append(out, p)
		}
		return nil
	})
	sort.Strings(out)
	return out
}

// pickView lists pdfs to add: the inbox, or a folder. The right side is
// the card raf guesses for the selected one.
type pickView struct {
	title string
	files func(a *App) []string
	inbox bool // i ignores, and the list follows the inbox
	c     cursor
	list  []string
	gen   int
	marks map[string]bool
	under string // the folder rows are shown under
}

func newPicker(a *App, title, under string, inbox bool, files func(a *App) []string) *pickView {
	v := &pickView{title: title, files: files, inbox: inbox, under: under,
		marks: map[string]bool{}, gen: -1}
	v.refresh(a)
	return v
}

func (v *pickView) cur() *cursor { return &v.c }

func (v *pickView) refresh(a *App) {
	v.list = v.files(a)
	v.gen = a.gen
	have := map[string]bool{}
	for _, f := range v.list {
		have[f] = true
	}
	for f := range v.marks {
		if !have[f] {
			delete(v.marks, f)
		}
	}
}

// show is how a file is named in the list: under the picker's folder, or
// by its name alone.
func (v *pickView) show(f string) string {
	if rel, err := filepath.Rel(v.under, f); v.under != "" && err == nil && !strings.HasPrefix(rel, "..") {
		return rel
	}
	return filepath.Base(f)
}

func (v *pickView) Draw(a *App, w, h int) []term.Line {
	if v.gen != a.gen {
		v.refresh(a)
	}
	lw := listWidth(w)
	rows := paneRows(h)
	title := term.Line{{Text: v.title, St: sBold}}
	if len(v.list) == 0 {
		msg := " no PDFs here"
		if v.inbox {
			msg = " nothing new"
		}
		return frame(w, h, lw, title, []term.Line{term.Text(msg, sDim)}, inboxInfo(a))
	}
	left := v.c.rows(len(v.list), rows, func(i int) term.Line {
		f := v.list[i]
		mark := term.Seg{Text: " "}
		if v.marks[f] {
			mark.St.BG = cMark
		}
		return spread(term.Line{mark, {Text: " " + trunc(v.show(f), lw-12)}}, term.Text(fileSize(f)+" ", sDim), lw)
	})
	g := a.guessOf(v.list[v.c.sel])
	g.poll(a)
	right := a.card(g.p, rightWidth(w, lw), rows, nil)
	if g.fetch != nil {
		right = append(right, nil, term.Text(" asking Crossref…", sDim))
	}
	return frame(w, h, lw, title, left, right)
}

// inboxInfo says where the inbox looks.
func inboxInfo(a *App) []term.Line {
	lines := []term.Line{term.Text(" The inbox looks in:", sDim)}
	for _, d := range a.cfg.Inbox {
		lines = append(lines, term.Text("   "+tilde(realPath(d)), term.Plain))
	}
	return append(lines, nil, term.Text(" Change it under [inbox] in the config.", sDim))
}

// fileSize is a size people read: 2.1 MB.
func fileSize(f string) string {
	fi, err := os.Stat(f)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%.1f MB", float64(fi.Size())/1e6)
}

func (v *pickView) Hints(a *App) []string {
	hs := []string{"a: add", "space: mark", "l: look"}
	if v.inbox {
		hs = append(hs, "i: ignore")
	}
	return append(hs, "h: back")
}

// targets are the marked files, or the selected one.
func (v *pickView) targets() []string {
	var out []string
	for _, f := range v.list {
		if v.marks[f] {
			out = append(out, f)
		}
	}
	if len(out) == 0 && v.c.sel < len(v.list) {
		out = append(out, v.list[v.c.sel])
	}
	return out
}

func (v *pickView) Key(a *App, k string) {
	if v.c.move(k, len(v.list), page(a)) {
		return
	}
	switch k {
	case "h", "left", "esc":
		a.pop()
		return
	}
	if len(v.list) == 0 {
		return
	}
	f := v.list[v.c.sel]
	switch k {
	case " ":
		v.marks[f] = !v.marks[f]
		if !v.marks[f] {
			delete(v.marks, f)
		}
		v.c.sel++
		v.c.fix(len(v.list), page(a))
	case "a", "enter":
		fs := v.targets()
		v.marks = map[string]bool{}
		a.push(newAdd(a, fs))
	case "l", "right":
		if err := a.launch(f); err != nil {
			a.fail(err)
		}
	case "i":
		if !v.inbox {
			return
		}
		fs := v.targets()
		for _, f := range fs {
			if err := config.SetIgnore(a.cfgPath, tildePath(f)); err != nil {
				a.fail(err)
				return
			}
		}
		a.conf()
		a.scan()
		a.say("%d ignored: under [ignore] in the config", len(fs))
	}
}

// tildePath writes home as ~/, for the config.
func tildePath(p string) string {
	if h := homeDir(); strings.HasPrefix(p, h+"/") {
		return "~" + p[len(h):]
	}
	return p
}

// clipTools are the clipboard's paste and copy commands: wl-clipboard on
// wayland, xclip or xsel on X (the clipboard setting can pick).
func (a *App) clipTools() (paste, put []string, err error) {
	way := a.cfg.Clipboard == "wayland" || a.cfg.Clipboard == "auto" && os.Getenv("WAYLAND_DISPLAY") != ""
	tools := [][3][]string{
		{{"wl-paste", "--no-newline"}, {"wl-copy"}},
		{{"xclip", "-o", "-selection", "clipboard"}, {"xclip", "-i", "-selection", "clipboard"}},
		{{"xsel", "-o", "-b"}, {"xsel", "-i", "-b"}},
	}
	if !way {
		tools = tools[1:]
	} else {
		tools = tools[:1]
	}
	for _, t := range tools {
		if _, err := exec.LookPath(t[0][0]); err == nil {
			return t[0], t[1], nil
		}
	}
	if way {
		return nil, nil, fmt.Errorf("clipboard needs wl-clipboard (wl-paste, wl-copy)")
	}
	return nil, nil, fmt.Errorf("clipboard needs xclip or xsel")
}

// clipRead is the clipboard's text.
func (a *App) clipRead() (string, error) {
	paste, _, err := a.clipTools()
	if err != nil {
		return "", err
	}
	out, err := exec.Command(paste[0], paste[1:]...).Output()
	if err != nil {
		return "", fmt.Errorf("clipboard: %s: %v", paste[0], err)
	}
	return string(out), nil
}

// clipWrite puts text on the clipboard.
func (a *App) clipWrite(s string) error {
	_, put, err := a.clipTools()
	if err != nil {
		return err
	}
	cmd := exec.Command(put[0], put[1:]...)
	cmd.Stdin = strings.NewReader(s)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("clipboard: %s: %v", put[0], err)
	}
	return nil
}

// clipPaths reads paths from pasted text: one per line, as a path, ~/path,
// 'quoted' or a file:// URI.
func clipPaths(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		l = strings.Trim(strings.TrimSpace(l), `'"`)
		if rest, ok := strings.CutPrefix(l, "file://"); ok {
			if u, err := url.PathUnescape(rest); err == nil {
				l = u
			}
		}
		if l == "" {
			continue
		}
		l = expand(homeDir(), l)
		if filepath.IsAbs(l) {
			out = append(out, filepath.Clean(l))
		}
	}
	return out
}

// paste adds what the clipboard holds: pdfs and links (a DOI, arXiv, a
// pdf to download) go to the add screen, a folder to the picker.
func (a *App) paste() {
	s, err := a.clipRead()
	if err != nil {
		a.fail(err)
		return
	}
	var items []string
	for _, l := range strings.Split(s, "\n") {
		if link := meta.Link(l); link != "" && !strings.HasPrefix(l, "file://") {
			items = append(items, link)
		}
	}
	for _, p := range clipPaths(s) {
		fi, err := os.Stat(p)
		switch {
		case err != nil:
		case fi.IsDir() && len(items) == 0:
			a.pickFolder(p)
			return
		case isPDF(p):
			items = append(items, p)
		}
	}
	if len(items) == 0 {
		a.fail(fmt.Errorf("clipboard: no PDF, folder or link: %.40q", s))
		return
	}
	a.push(newAdd(a, items))
}

// pickFolder opens the picker on a folder's pdfs.
func (a *App) pickFolder(dir string) {
	a.push(newPicker(a, tilde(dir), dir, false, func(*App) []string { return pdfsIn(dir) }))
}
