// Package find looks through folders for pdfs, and tells which look like
// papers. What it learns of a file is kept in a cache, so only new files
// are looked into again.
package find

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// File is a pdf found on disk.
type File struct {
	Path   string
	Size   int64
	Mtime  int64
	Pages  int
	Likely bool // looks like a paper
	Looked bool // looked inside: Pages and Likely are known
}

// Walk lists the pdfs under the roots, many folders at once. Hidden files
// and folders, links, and what skip says are left out.
func Walk(roots []string, skip func(path string) bool) []*File {
	var (
		mu  sync.Mutex
		out []*File
		wg  sync.WaitGroup
		sem = make(chan struct{}, 16)
	)
	var walk func(dir string)
	walk = func(dir string) {
		defer wg.Done()
		sem <- struct{}{}
		ents, err := os.ReadDir(dir)
		<-sem
		if err != nil {
			return
		}
		for _, e := range ents {
			p := filepath.Join(dir, e.Name())
			if strings.HasPrefix(e.Name(), ".") || skip(p) {
				continue
			}
			switch {
			case e.IsDir():
				wg.Add(1)
				go walk(p)
			case e.Type().IsRegular() && strings.EqualFold(filepath.Ext(p), ".pdf"):
				fi, err := e.Info()
				if err != nil {
					continue
				}
				mu.Lock()
				out = append(out, &File{Path: p, Size: fi.Size(), Mtime: fi.ModTime().Unix()})
				mu.Unlock()
			}
		}
	}
	for _, r := range roots {
		if !skip(r) {
			wg.Add(1)
			go walk(r)
		}
	}
	wg.Wait()
	slices.SortFunc(out, func(a, b *File) int { return strings.Compare(a.Path, b.Path) })
	return slices.CompactFunc(out, func(a, b *File) bool { return a.Path == b.Path }) // roots inside roots
}

// Likely reports whether a pdf looks like a paper: 4 to 60 pages, and a
// DOI, an arXiv id or an abstract on its first pages.
func Likely(pages int, firstPages string) bool {
	t := strings.ToLower(firstPages)
	return pages >= 4 && pages <= 60 &&
		(doiRe.MatchString(t) || strings.Contains(t, "arxiv") || strings.Contains(t, "abstract"))
}

var doiRe = regexp.MustCompile(`\b10\.\d{4,9}/\S`)

// LoadCache reads what was learned before, by path.
func LoadCache(path string) map[string]File {
	out := map[string]File{}
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		p := strings.SplitN(sc.Text(), "\t", 5)
		if len(p) != 5 {
			continue
		}
		size, _ := strconv.ParseInt(p[0], 10, 64)
		mtime, _ := strconv.ParseInt(p[1], 10, 64)
		pages, _ := strconv.Atoi(p[2])
		out[p[4]] = File{Path: p[4], Size: size, Mtime: mtime, Pages: pages, Likely: p[3] == "1", Looked: true}
	}
	return out
}

// SaveCache keeps what was learned of the files looked into.
func SaveCache(path string, files []*File) error {
	var b strings.Builder
	for _, f := range files {
		if f.Looked {
			l := 0
			if f.Likely {
				l = 1
			}
			fmt.Fprintf(&b, "%d\t%d\t%d\t%d\t%s\n", f.Size, f.Mtime, f.Pages, l, f.Path)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
