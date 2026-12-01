package ui

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"raf/internal/lib"
)

// textIndex is the text of every pdf, for ?. pdftotext makes it once, in
// the background, into ~/.cache/raf/text/HASH.txt; after that it is read
// from there.
type textIndex struct {
	dir    string
	mu     sync.Mutex
	text   map[string]string // pdf hash: its text, lowercase, ready to search
	queued map[string]bool
	todo   atomic.Int64
	done   atomic.Int64
	ver    atomic.Int64 // bumped with each text, so lists filter again
}

// fullText is the index, with every pdf of the library queued.
func (a *App) fullText() (*textIndex, error) {
	if _, err := exec.LookPath("pdftotext"); err != nil {
		return nil, errors.New("? needs pdftotext (poppler)")
	}
	if a.ft == nil {
		a.ft = &textIndex{dir: filepath.Join(cacheDir(), "text"), text: map[string]string{}, queued: map[string]bool{}}
	}
	a.ft.queue(a.papers)
	return a.ft, nil
}

// cacheDir is ~/.cache/raf.
func cacheDir() string {
	d := os.Getenv("XDG_CACHE_HOME")
	if d == "" {
		d = filepath.Join(homeDir(), ".cache")
	}
	return filepath.Join(d, "raf")
}

// queue reads the text of pdfs not read yet, a few at once.
func (x *textIndex) queue(ps []*lib.Paper) {
	var jobs []*lib.Paper
	x.mu.Lock()
	for _, p := range ps {
		if p.PDF != "" && p.Hash != "" && !x.queued[p.Hash] {
			x.queued[p.Hash] = true
			jobs = append(jobs, p)
		}
	}
	x.mu.Unlock()
	if len(jobs) == 0 {
		return
	}
	x.todo.Add(int64(len(jobs)))
	ch := make(chan *lib.Paper)
	go func() {
		for _, p := range jobs {
			ch <- p
		}
		close(ch)
	}()
	for range min(runtime.NumCPU(), len(jobs)) {
		go func() {
			for p := range ch {
				t := searchable(x.read(p.Hash, p.PDF))
				x.mu.Lock()
				x.text[p.Hash] = t
				x.mu.Unlock()
				x.ver.Add(1)
				x.done.Add(1)
			}
		}()
	}
}

// busy reports whether pdfs are still being read.
func (x *textIndex) busy() bool { return x != nil && x.done.Load() < x.todo.Load() }

func (x *textIndex) get(hash string) string {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.text[hash]
}

// read is a pdf's text: from the cache, else from pdftotext, then kept.
// A pdf with no text (a scan) or a broken one is kept as empty, so it is
// not tried again.
func (x *textIndex) read(hash, pdf string) string {
	path := filepath.Join(x.dir, hash+".txt")
	if b, err := os.ReadFile(path); err == nil {
		return string(b)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, _ := exec.CommandContext(ctx, "pdftotext", "-q", "-enc", "UTF-8", pdf, "-").Output()
	if ctx.Err() == nil && os.MkdirAll(x.dir, 0o755) == nil {
		tmp := filepath.Join(x.dir, "."+hash+".tmp")
		if os.WriteFile(tmp, b, 0o644) == nil {
			os.Rename(tmp, path)
		}
	}
	return string(b)
}

// unligature spells out the ligatures pdfs are full of (ﬂow: flow).
var unligature = strings.NewReplacer("ﬀ", "ff", "ﬁ", "fi", "ﬂ", "fl", "ﬃ", "ffi", "ﬄ", "ffl", "ﬅ", "st", "ﬆ", "st")

// searchable is text made ready to search: lowercase, ligatures spelled
// out, and words split at a line end joined (vegeta-\ntion).
func searchable(s string) string {
	return strings.ReplaceAll(unligature.Replace(strings.ToLower(s)), "-\n", "")
}

// hits is how often the rarest of the words comes up in a paper's pdf and
// abstract, so a paper is as good as its weakest word: 0 if one never
// does.
func (a *App) hits(p *lib.Paper, words []string) int {
	t := strings.ToLower(p.Abstract + "\n" + a.lightText(p))
	if a.ft != nil && p.Hash != "" {
		t += "\n" + a.ft.get(p.Hash)
	}
	n := -1
	for _, w := range words {
		if c := strings.Count(t, w); n < 0 || c < n {
			n = c
		}
	}
	return max(n, 0)
}

// snippet is the pdf line where the words come up most, with the lines
// around it. Kept for the last paper asked, since the card is drawn often.
func (a *App) snippet(p *lib.Paper, words []string) string {
	key := p.Hash + "\x00" + strings.Join(words, " ")
	if a.snipKey == key {
		return a.snip
	}
	a.snipKey, a.snip = key, ""
	text := a.lightText(p) + p.Abstract
	if a.ft != nil && p.Hash != "" {
		if b, err := os.ReadFile(filepath.Join(a.ft.dir, p.Hash+".txt")); err == nil {
			text = strings.ReplaceAll(unligature.Replace(string(b)), "-\n", "") + "\n" + text
		}
	}
	// The line with the most of the words, rare words counting more:
	// "quadrant" over "analysis".
	low := strings.ToLower(text)
	weight := map[string]float64{}
	for _, w := range words {
		weight[w] = 1 / float64(strings.Count(low, w)+1)
	}
	lines := strings.Split(text, "\n")
	best, most := -1, 0.0
	for i, l := range lines {
		ll := strings.ToLower(l)
		n := 0.0
		for _, w := range words {
			if strings.Contains(ll, w) {
				n += weight[w]
			}
		}
		if n > most {
			best, most = i, n
		}
	}
	if best < 0 {
		return ""
	}
	around := lines[max(best-1, 0):min(best+2, len(lines))]
	a.snip = window(strings.Join(strings.Fields(strings.Join(around, " ")), " "), words[0], 300)
	return a.snip
}

// window cuts s to about n bytes around the first word, at spaces.
func window(s, word string, n int) string {
	if len(s) <= n {
		return s
	}
	i := max(strings.Index(strings.ToLower(s), word), 0)
	start := max(i-n/3, 0)
	if j := strings.IndexByte(s[start:], ' '); start > 0 && j >= 0 {
		start += j + 1
	}
	end := min(start+n, len(s))
	if j := strings.LastIndexByte(s[start:end], ' '); end < len(s) && j > 0 {
		end = start + j
	}
	out := s[start:end]
	if start > 0 {
		out = "… " + out
	}
	if end < len(s) {
		out += " …"
	}
	return out
}
