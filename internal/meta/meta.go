// Package meta finds a new paper's data: offline from the pdf itself
// (pdfinfo, the first pages' text), and from Crossref when a DOI is found.
package meta

import (
	"cmp"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"raf/internal/lib"
)

var (
	doiRe   = regexp.MustCompile(`(?i)\b(10\.\d{4,9}/[^\s"<>,;]+)`)
	arxivRe = regexp.MustCompile(`(?i)arxiv:\s*([0-9]{4}\.[0-9]{4,5})`)
	tagRe   = regexp.MustCompile(`<[^>]*>`)
)

// Guess is a paper's data from the pdf alone: the title in its info if
// it looks real, else the biggest text on its first page, else its file
// name; authors from its info or file name; a DOI or arXiv id from its
// first pages. Page is that text, for checking a fetch later.
func Guess(path string) (p lib.Paper, page string) {
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	p.Title, p.Authors, p.Year = lib.Guess(name)
	info := pdfinfo(path)
	if t := info["Title"]; realTitle(t) {
		p.Title = t
	} else if t := BigTitle(path); t != "" {
		p.Title = sentence(t)
	}
	if a := info["Author"]; a != "" && len(a) < 300 && !strings.ContainsAny(a, "\\/") {
		p.Authors = authors(a)
	}
	b, _ := exec.Command("pdftotext", "-q", "-l", "2", "-enc", "UTF-8", path, "-").Output()
	page = string(b)
	p.DOI = findDOI(info["Subject"] + "\n" + info["Keywords"] + "\n" + page)
	if m := arxivRe.FindStringSubmatch(page); m != nil {
		p.Arxiv = m[1]
	}
	return p, page
}

// authors reads a pdf's Author: "A B; C D", "A B, C D, E F" or "A B and
// C D". One comma is "Nepf, Heidi", a single name.
func authors(a string) string {
	a = strings.ReplaceAll(a, " and ", ";")
	sep := ";"
	if !strings.Contains(a, ";") && strings.Count(a, ",") > 1 {
		sep = ","
	}
	var out []string
	for _, n := range strings.Split(a, sep) {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	return strings.Join(out, "; ")
}

// realTitle reports whether a pdf's Title is the paper's, not a file
// name or a word processor's ("Microsoft Word - draft3.docx").
func realTitle(t string) bool {
	lt := strings.ToLower(t)
	if len(strings.Fields(t)) < 3 || strings.HasPrefix(lt, "microsoft") || strings.HasPrefix(lt, "untitled") {
		return false
	}
	for _, ext := range []string{".doc", ".pdf", ".tex", ".dvi", ".indd"} {
		if strings.Contains(lt, ext) {
			return false
		}
	}
	return true
}

// pdfinfo is the info of a pdf: Title, Author, Pages...
func pdfinfo(path string) map[string]string {
	out := map[string]string{}
	b, _ := exec.Command("pdfinfo", "-enc", "UTF-8", path).Output()
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(l, ":"); ok {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out
}

// findDOI is the first DOI in text, without the dot or bracket after it.
func findDOI(text string) string {
	m := doiRe.FindStringSubmatch(text)
	if m == nil {
		return ""
	}
	// ASCE pdfs give ( and ) as 共 and 兲.
	d := strings.TrimRight(strings.NewReplacer("共", "(", "兲", ")").Replace(m[1]), ".:]}'")
	for strings.HasSuffix(d, ")") && strings.Count(d, "(") < strings.Count(d, ")") {
		d = strings.TrimRight(d[:len(d)-1], ".:")
	}
	return d
}

// Crossref asks Crossref for the data of a DOI. Only that DOI is sent.
func Crossref(ctx context.Context, doi string) (lib.Paper, error) {
	var p lib.Paper
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", "https://api.crossref.org/works/"+url.PathEscape(doi), nil)
	if err != nil {
		return p, err
	}
	req.Header.Set("User-Agent", "raf (a paper manager)")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return p, errors.New("crossref: no answer")
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return p, fmt.Errorf("crossref does not know %s", doi)
	}
	if resp.StatusCode != 200 {
		return p, fmt.Errorf("crossref: %s", resp.Status)
	}
	var r struct {
		Message struct {
			DOI       string
			Title     []string
			Container []string `json:"container-title"`
			Abstract  string
			Author    []struct{ Given, Family, Name string }
			Issued    struct {
				Parts [][]int `json:"date-parts"`
			}
		}
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return p, fmt.Errorf("crossref: %v", err)
	}
	m := r.Message
	p.DOI = m.DOI
	if len(m.Title) > 0 {
		p.Title = plain(m.Title[0])
	}
	if len(m.Container) > 0 {
		p.Venue = plain(m.Container[0])
	}
	var names []string
	for _, a := range m.Author {
		n := strings.TrimSpace(unshout(a.Given) + " " + unshout(a.Family))
		if n == "" {
			n = a.Name
		}
		names = append(names, n)
	}
	p.Authors = strings.Join(names, "; ")
	if len(m.Issued.Parts) > 0 && len(m.Issued.Parts[0]) > 0 && m.Issued.Parts[0][0] > 0 {
		p.Year = strconv.Itoa(m.Issued.Parts[0][0])
	}
	p.Abstract = strings.TrimPrefix(plain(m.Abstract), "Abstract ")
	if p.Title == "" {
		return p, fmt.Errorf("crossref has no title for %s", doi)
	}
	return p, nil
}

// unshout writes a name given in capitals the usual way: BEAL is Beal,
// SAND-JENSEN is Sand-Jensen. Other names stay as they are.
func unshout(s string) string {
	if s != strings.ToUpper(s) || strings.ToLower(s) == s {
		return s
	}
	rs := []rune(strings.ToLower(s))
	for i := range rs {
		if i == 0 || strings.ContainsRune(" -'’.", rs[i-1]) {
			rs[i] = unicode.ToUpper(rs[i])
		}
	}
	return string(rs)
}

// sentence writes a title given in capitals as a sentence: only its
// first letter big. Other titles stay as they are.
func sentence(s string) string {
	if s != strings.ToUpper(s) || strings.ToLower(s) == s {
		return s
	}
	rs := []rune(strings.ToLower(s))
	rs[0] = unicode.ToUpper(rs[0])
	return string(rs)
}

// plain is rich text (<i>, <jats:p>) as plain text.
func plain(s string) string {
	return strings.Join(strings.Fields(html.UnescapeString(tagRe.ReplaceAllString(s, " "))), " ")
}

// OnPage reports whether a title is on the pdf's first pages, so a DOI
// found there (maybe of a cited paper) is the pdf's own. The first five
// words are enough.
func OnPage(title, page string) bool {
	norm := func(s string) string {
		return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r > 127)
		}), " ")
	}
	w := strings.Fields(norm(title))
	if len(w) == 0 {
		return false
	}
	return strings.Contains(norm(strings.ReplaceAll(page, "-\n", "")), strings.Join(w[:min(5, len(w))], " "))
}

// Peek is a pdf's page count and the text of its first two pages.
func Peek(path string) (pages int, text string) {
	pages, _ = strconv.Atoi(pdfinfo(path)["Pages"])
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	b, _ := exec.CommandContext(ctx, "pdftotext", "-q", "-l", "2", "-enc", "UTF-8", path, "-").Output()
	return pages, string(b)
}

var wordRe = regexp.MustCompile(`<word xMin="[^"]*" yMin="([^"]*)" xMax="[^"]*" yMax="([^"]*)">([^<]*)</word>`)

// BigTitle guesses a pdf's title from how it looks: the run of words in
// the biggest font on its first page, 3 to 40 words long. "" if none.
func BigTitle(path string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	b, _ := exec.CommandContext(ctx, "pdftotext", "-q", "-f", "1", "-l", "1", "-bbox", path, "-").Output()
	type run struct {
		size  float64
		words []string
	}
	var runs []run
	lastY := -1.0
	for _, m := range wordRe.FindAllStringSubmatch(string(b), 2000) {
		y0, _ := strconv.ParseFloat(m[1], 64)
		y1, _ := strconv.ParseFloat(m[2], 64)
		size := y1 - y0
		n := len(runs)
		// The same run: about the same size, on the same or the next line.
		if n > 0 && math.Abs(size-runs[n-1].size) <= 0.12*runs[n-1].size && y0-lastY < 2*size {
			runs[n-1].words = append(runs[n-1].words, html.UnescapeString(m[3]))
		} else {
			runs = append(runs, run{size, []string{html.UnescapeString(m[3])}})
		}
		lastY = y1
	}
	best := run{}
	for _, r := range runs {
		t := strings.Join(r.words, " ")
		if len(r.words) >= 3 && len(r.words) <= 40 && r.size > best.size*1.05 && !header(t) {
			best = r
		}
	}
	return strings.Join(best.words, " ")
}

// header reports whether big text is a journal's name or a cover sheet's,
// not a title: Journal of Fluid Mechanics, Advances in Water Resources.
func header(t string) bool {
	lt := strings.ToLower(t)
	for _, p := range []string{"journal of", "advances in", "science of the", "proceedings", "annual review",
		"transactions", "international journal", "letters"} {
		if strings.HasPrefix(lt, p) {
			return true
		}
	}
	for _, w := range []string{"published", "jstor", "elsevier", "springer", "copyright", "©", "downloaded",
		"issn", "volume", "vol.", "contents lists", "journal homepage", "www.", "http", "research article",
		"original article", "original paper", "press"} {
		if strings.Contains(lt, w) {
			return true
		}
	}
	return false
}

// Arxiv asks arXiv for the data of a paper by its id (2101.00001). Only
// the id is sent.
func Arxiv(ctx context.Context, id string) (lib.Paper, error) {
	var p lib.Paper
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", "https://export.arxiv.org/api/query?id_list="+url.QueryEscape(id), nil)
	if err != nil {
		return p, err
	}
	req.Header.Set("User-Agent", "raf (a paper manager)")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return p, errors.New("arxiv: no answer")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return p, fmt.Errorf("arxiv: %s", resp.Status)
	}
	var feed struct {
		Entry []struct {
			Title     string `xml:"title"`
			Summary   string `xml:"summary"`
			Published string `xml:"published"`
			Author    []struct {
				Name string `xml:"name"`
			} `xml:"author"`
			DOI     string `xml:"http://arxiv.org/schemas/atom doi"`
			Journal string `xml:"http://arxiv.org/schemas/atom journal_ref"`
		} `xml:"entry"`
	}
	if err := xml.NewDecoder(resp.Body).Decode(&feed); err != nil {
		return p, fmt.Errorf("arxiv: %v", err)
	}
	if len(feed.Entry) == 0 || strings.TrimSpace(feed.Entry[0].Title) == "" {
		return p, fmt.Errorf("arxiv does not know %s", id)
	}
	e := feed.Entry[0]
	var names []string
	for _, a := range e.Author {
		names = append(names, strings.TrimSpace(a.Name))
	}
	p = lib.Paper{Title: plain(e.Title), Authors: strings.Join(names, "; "), Abstract: plain(e.Summary),
		Arxiv: id, DOI: e.DOI, Venue: cmp.Or(plain(e.Journal), "arXiv")}
	if len(e.Published) >= 4 {
		p.Year = e.Published[:4]
	}
	return p, nil
}

var (
	doiLinkRe   = regexp.MustCompile(`(?i)^(?:https?://(?:dx\.)?doi\.org/|doi:\s*)?(10\.\d{4,9}/\S+)$`)
	arxivLinkRe = regexp.MustCompile(`(?i)^(?:https?://(?:www\.|export\.)?arxiv\.org/(?:abs|pdf)/|arxiv:\s*)([0-9]{4}\.[0-9]{4,5})(?:v\d+)?(?:\.pdf)?$`)
)

// Link reads a pasted line as a link to a paper: "doi:10.1/x",
// "arxiv:2101.00001" or "https://..." for a pdf to download. "" when it
// is none.
func Link(s string) string {
	s = strings.TrimSpace(s)
	switch {
	case arxivLinkRe.MatchString(s):
		return "arxiv:" + arxivLinkRe.FindStringSubmatch(s)[1]
	case doiLinkRe.MatchString(s):
		return "doi:" + strings.TrimRight(doiLinkRe.FindStringSubmatch(s)[1], ".,;")
	case strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://"):
		return s
	}
	return ""
}

// Download gets the pdf at a link into dir, counting the bytes in got as
// they come. A page that is not a pdf (a login page) is an error.
func Download(ctx context.Context, link, dir string, got *atomic.Int64) (string, error) {
	if id, ok := strings.CutPrefix(link, "arxiv:"); ok {
		link = "https://arxiv.org/pdf/" + id
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", link, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "raf (a paper manager)")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("download: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("download: %s", resp.Status)
	}
	name := strings.Map(func(r rune) rune { // a file name from the link: no / or odd letters
		if r == '/' || r == '*' || r < ' ' {
			return -1
		}
		return r
	}, path.Base(resp.Request.URL.Path))
	if name == "" || name == "." {
		name = "download"
	}
	if !strings.HasSuffix(strings.ToLower(name), ".pdf") {
		name += ".pdf"
	}
	f, err := os.CreateTemp(dir, "*-"+name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	head := make([]byte, 5)
	n, _ := io.ReadFull(resp.Body, head)
	if string(head[:n]) != "%PDF-" {
		os.Remove(f.Name())
		return "", errors.New("the link gives a web page, not a PDF (a login?)")
	}
	f.Write(head[:n])
	_, err = io.Copy(f, io.TeeReader(io.LimitReader(resp.Body, 300<<20), counter{got}))
	if err != nil {
		os.Remove(f.Name())
		return "", fmt.Errorf("download: %v", err)
	}
	return f.Name(), nil
}

type counter struct{ n *atomic.Int64 }

func (c counter) Write(b []byte) (int, error) { c.n.Add(int64(len(b))); return len(b), nil }
