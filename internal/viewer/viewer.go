// Package viewer reads where you are in your papers from the pdf viewers'
// own databases: zathura (by file path) and sioyek (by the file's md5).
// It never changes them.
package viewer

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"raf/internal/lib"
	"raf/internal/sqlite"
)

// Place is where you were in a paper.
type Place struct {
	Page, Pages int       // the page you were on (from 1), of how many
	At          float64   // how far through, 0 to 1
	Time        time.Time // when you were there last
	Viewer      string    // zathura or sioyek
}

// End reports whether you got to the end.
func (p Place) End() bool { return p.At >= 0.95 || p.Pages > 0 && p.Page >= p.Pages }

// Highlight is a passage you marked in sioyek.
type Highlight struct {
	Text, Note string
	Page       int
}

// Data is what the viewers know of the library's papers, by paper name.
type Data struct {
	Places     map[string]Place
	Highlights map[string][]Highlight
}

// DataHome is ~/.local/share, where the viewers keep their databases.
func DataHome() string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return d
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".local", "share")
}

// Read reads both viewers. A viewer that was never used is no error.
func Read(home string, ps []*lib.Paper) (*Data, []error) {
	d := &Data{Places: map[string]Place{}, Highlights: map[string][]Highlight{}}
	var errs []error
	if err := zathura(filepath.Join(home, "zathura", "bookmarks.sqlite"), ps, d); err != nil {
		errs = append(errs, err)
	}
	if err := sioyek(filepath.Join(home, "sioyek", "shared.db"), ps, d); err != nil {
		errs = append(errs, err)
	}
	return d, errs
}

// open copies a viewer's database; nil when there is none.
func open(path, name string) (*sqlite.DB, error) {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	db, err := sqlite.Open(path)
	if err != nil {
		return nil, errors.New(name + " progress: " + err.Error())
	}
	return db, nil
}

// put keeps a place if it is newer than the one from the other viewer.
func (d *Data) put(name string, p Place) {
	if old, ok := d.Places[name]; !ok || p.Time.After(old.Time) {
		d.Places[name] = p
	}
}

// utc reads the viewers' times, which are UTC.
func utc(s string) time.Time {
	t, _ := time.ParseInLocation("2006-01-02 15:04:05", s, time.UTC)
	return t
}

func zathura(path string, ps []*lib.Paper, d *Data) error {
	db, err := open(path, "zathura")
	if db == nil {
		return err
	}
	defer db.Close()
	var rows []struct {
		File string
		Page int
		Y    float64
		Time string
	}
	if err := db.Query(`select file, page, position_y y, time from fileinfo`, &rows); err != nil {
		return errors.New("zathura progress: " + err.Error())
	}
	byFile := map[string]*lib.Paper{}
	for _, p := range ps {
		if p.PDF != "" {
			byFile[p.PDF] = p
		}
	}
	var seen []*lib.Paper
	for _, r := range rows {
		if p := byFile[r.File]; p != nil {
			seen = append(seen, p)
		}
	}
	warm(seen)
	for _, r := range rows {
		p := byFile[r.File]
		if p == nil {
			continue
		}
		pl := Place{Page: r.Page + 1, At: r.Y, Time: utc(r.Time), Viewer: "zathura"}
		pl.Pages, _ = size(p)
		d.put(p.Name, pl)
	}
	return nil
}

func sioyek(path string, ps []*lib.Paper, d *Data) error {
	db, err := open(path, "sioyek")
	if db == nil {
		return err
	}
	defer db.Close()
	var books []struct {
		MD5  string
		Y    float64
		Time string
	}
	var lights []struct {
		MD5, Text, Note string
		Y               float64
	}
	if err := db.Query(`select path md5, offset_y y, last_access_time time from opened_books`, &books); err == nil {
		err = db.Query(`select document_path md5, desc text, text_annot note, begin_y y from highlights order by begin_y`, &lights)
	}
	if err != nil {
		return errors.New("sioyek progress: " + err.Error())
	}
	byMD5 := map[string]*lib.Paper{}
	for _, p := range ps {
		if p.PDF != "" && p.Hash != "" {
			byMD5[p.Hash] = p
		}
	}
	// Sioyek keeps places as a y down the pages laid end to end, in
	// points: the page is that y over the page height.
	page := func(p *lib.Paper, y float64) (n, pages int, at float64) {
		pages, h := size(p)
		if pages == 0 || h == 0 {
			return 0, 0, 0
		}
		n = min(int(y/h)+1, pages)
		return n, pages, min(y/(h*float64(pages)), 1)
	}
	var seen []*lib.Paper
	for _, b := range books {
		if p := byMD5[b.MD5]; p != nil {
			seen = append(seen, p)
		}
	}
	warm(seen)
	for _, b := range books {
		if p := byMD5[b.MD5]; p != nil {
			n, pages, at := page(p, b.Y)
			d.put(p.Name, Place{Page: n, Pages: pages, At: at, Time: utc(b.Time), Viewer: "sioyek"})
		}
	}
	for _, l := range lights {
		if p := byMD5[l.MD5]; p != nil && strings.TrimSpace(l.Text) != "" {
			n, _, _ := page(p, l.Y)
			h := Highlight{Text: strings.Join(strings.Fields(l.Text), " "), Note: strings.TrimSpace(l.Note), Page: n}
			d.Highlights[p.Name] = append(d.Highlights[p.Name], h)
		}
	}
	return nil
}

var (
	sizesMu sync.Mutex
	sizes   = map[string][2]float64{} // pdf hash: pages, first page height
)

// warm reads the sizes of pdfs, a few at once.
func warm(ps []*lib.Paper) {
	ch := make(chan *lib.Paper)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range ch {
				size(p)
			}
		}()
	}
	for _, p := range ps {
		ch <- p
	}
	close(ch)
	wg.Wait()
}

// size is a pdf's page count and first page height in points, from
// pdfinfo, kept by hash.
func size(p *lib.Paper) (pages int, height float64) {
	sizesMu.Lock()
	s, ok := sizes[p.Hash]
	sizesMu.Unlock()
	if !ok {
		out, _ := exec.Command("pdfinfo", p.PDF).Output()
		for _, l := range strings.Split(string(out), "\n") {
			k, v, _ := strings.Cut(l, ":")
			f := strings.Fields(v)
			switch {
			case k == "Pages" && len(f) > 0:
				s[0], _ = strconv.ParseFloat(f[0], 64)
			case k == "Page size" && len(f) > 2:
				s[1], _ = strconv.ParseFloat(f[2], 64)
			}
		}
		sizesMu.Lock()
		sizes[p.Hash] = s
		sizesMu.Unlock()
	}
	return int(s[0]), s[1]
}
