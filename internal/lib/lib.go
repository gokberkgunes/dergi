// Package lib is the library: three flat folders under one root.
// pdf/x.pdf is a paper, raf/x.raf its data, md/x.md its notes.
// There is no index: the pdf folder is the list.
package lib

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Library is a library root.
type Library struct {
	Root string
	// Guess reads a new pdf's data, better than its file name can (the pdf's
	// own title, a DOI on its first page). Nil uses the file name only.
	Guess func(pdf string) Paper
}

// Today is the day stamped on new papers and opens. Tests change it.
var Today = func() string { return time.Now().Format("2006-01-02") }

func (l *Library) dir(kind string) string { return filepath.Join(l.Root, kind) }

// PDFDir is where the pdfs are.
func (l *Library) PDFDir() string { return l.dir("pdf") }

// RafPath is the data file of a paper.
func (l *Library) RafPath(name string) string { return filepath.Join(l.dir("raf"), name+".raf") }

// NotesPath is the notes file of a paper.
func (l *Library) NotesPath(name string) string { return filepath.Join(l.dir("md"), name+".md") }

// Init makes the three folders.
func (l *Library) Init() error {
	for _, k := range []string{"pdf", "raf", "md"} {
		if err := os.MkdirAll(l.dir(k), 0o755); err != nil {
			return err
		}
	}
	return nil
}

// list reads one folder: file names without ext, to their paths.
// Dotfiles, folders and other extensions are skipped.
func (l *Library) list(kind, ext string) (map[string]string, error) {
	ents, err := os.ReadDir(l.dir(kind))
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, e := range ents {
		n := e.Name()
		if strings.HasPrefix(n, ".") || len(n) <= len(ext) || !strings.EqualFold(n[len(n)-len(ext):], ext) {
			continue
		}
		p := filepath.Join(l.dir(kind), n)
		if fi, err := os.Stat(p); err != nil || !fi.Mode().IsRegular() { // follows links
			continue
		}
		if name := n[:len(n)-len(ext)]; out[name] == "" {
			out[name] = p
		}
	}
	return out, nil
}

// Scan reads the library. A pdf without a .raf gets one, with a guessed
// title. A .raf whose pdf is gone is paired again by hash with a new pdf
// (one renamed in lf), and its notes follow. Errors don't stop the scan.
func (l *Library) Scan() ([]*Paper, []error) {
	var errs []error
	pdfs, err := l.list("pdf", ".pdf")
	if err != nil {
		return nil, []error{err}
	}
	rafs, err := l.list("raf", ".raf")
	if err != nil {
		return nil, []error{err}
	}
	byName := map[string]*Paper{}
	for name, path := range rafs {
		p := &Paper{Name: name}
		data, err := os.ReadFile(path)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		p.parse(data)
		byName[name] = p
	}

	var fresh []string // pdfs without a .raf
	for name := range pdfs {
		if byName[name] == nil {
			fresh = append(fresh, name)
		}
	}
	sort.Strings(fresh)
	lone := map[string]*Paper{} // .raf files whose pdf is gone, by hash
	for name, p := range byName {
		if pdfs[name] == "" && p.Hash != "" {
			lone[p.Hash] = p
		}
	}
	hashes := map[string]string{}
	for _, name := range fresh {
		if len(lone) == 0 {
			break
		}
		h, err := HashFile(pdfs[name])
		if err != nil {
			errs = append(errs, err)
			continue
		}
		hashes[name] = h
		p := lone[h]
		if p == nil {
			continue
		}
		if err := l.rename(p.Name, name); err != nil {
			errs = append(errs, err)
			continue
		}
		delete(lone, h)
		delete(byName, p.Name)
		p.Name = name
		byName[name] = p
	}
	var news []*Paper
	for _, name := range fresh {
		if byName[name] == nil { // not paired again above
			news = append(news, &Paper{Name: name})
		}
	}
	l.guess(news, pdfs)
	for _, p := range news {
		name := p.Name
		p.Added = Today()
		p.Hash = hashes[name]
		if p.Hash == "" {
			if p.Hash, err = HashFile(pdfs[name]); err != nil {
				errs = append(errs, err)
			}
		}
		if err := l.Save(p); err != nil {
			errs = append(errs, err)
		}
		byName[name] = p
	}

	papers := make([]*Paper, 0, len(byName))
	for name, p := range byName {
		p.PDF = pdfs[name]
		if p.PDF != "" && len(p.Hash) != 32 { // none yet, or an old sha256
			var err error
			if p.Hash, err = HashFile(p.PDF); err == nil {
				err = l.Save(p, "hash")
			}
			if err != nil {
				errs = append(errs, err)
			}
		}
		if p.Err != nil {
			errs = append(errs, p.Err)
		}
		papers = append(papers, p)
	}
	sort.Slice(papers, func(i, j int) bool { return papers[i].Name < papers[j].Name })
	return papers, errs
}

// guess fills in new papers' data, a few at once: from l.Guess, else
// from their file names.
func (l *Library) guess(ps []*Paper, pdfs map[string]string) {
	ch := make(chan *Paper)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range ch {
				name := p.Name
				if l.Guess != nil {
					*p = l.Guess(pdfs[name])
					p.Name, p.lines = name, nil
				}
				if p.Title == "" {
					p.Title, p.Authors, p.Year = Guess(name)
				}
			}
		}()
	}
	for _, p := range ps {
		ch <- p
	}
	close(ch)
	wg.Wait()
}

// rename moves a paper's .raf and notes to a new name. The pdf is not
// touched.
func (l *Library) rename(from, to string) error {
	if _, err := os.Stat(l.RafPath(to)); err == nil {
		return fmt.Errorf("%s.raf exists", to)
	}
	if err := os.Rename(l.RafPath(from), l.RafPath(to)); err != nil {
		return err
	}
	if _, err := os.Stat(l.NotesPath(to)); err == nil {
		return nil // notes are already there: leave both
	}
	err := os.Rename(l.NotesPath(from), l.NotesPath(to))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// Save writes the given keys of a paper to its .raf, keeping the other
// lines as they are. A new .raf gets every key, so editing it shows what
// can be set.
func (l *Library) Save(p *Paper, keys ...string) error {
	if p.lines == nil {
		keys = Fields
	}
	for _, k := range keys {
		p.set(k)
	}
	return writeFile(l.RafPath(p.Name), []byte(strings.Join(p.lines, "\n")+"\n"))
}

// writeFile replaces a file in one step, so a crash leaves the old one.
func writeFile(path string, data []byte) error {
	tmp := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".tmp")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// HashFile is the md5 of a file, in hex: how a pdf is known when it is
// renamed, and how sioyek knows it too. Not for security.
func HashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
