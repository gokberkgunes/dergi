// Package zotero reads a Zotero library and copies it into raf, once.
// Zotero is never changed: its database is copied to a temp folder and
// read there with sqlite3, so Zotero may stay open.
package zotero

import (
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"raf/internal/lib"
	"raf/internal/sqlite"
)

// Find is the Zotero data folder: the one set in Zotero's prefs, else
// ~/Zotero. "" when there is no zotero.sqlite.
func Find(home string) string {
	dirs := []string{}
	prefs, _ := filepath.Glob(filepath.Join(home, ".zotero/zotero/*/prefs.js"))
	for _, p := range prefs {
		if d := pref(p, "extensions.zotero.dataDir"); d != "" {
			dirs = append(dirs, d)
		}
	}
	dirs = append(dirs, filepath.Join(home, "Zotero"))
	for _, d := range dirs {
		if _, err := os.Stat(filepath.Join(d, "zotero.sqlite")); err == nil {
			return d
		}
	}
	return ""
}

var prefRe = regexp.MustCompile(`^user_pref\("([^"]+)",\s*("(?:[^"\\]|\\.)*")\);`)

// pref is a string pref from a prefs.js, or "".
func pref(file, key string) string {
	b, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		if m := prefRe.FindStringSubmatch(l); m != nil && m[1] == key {
			v, _ := strconv.Unquote(m[2])
			return v
		}
	}
	return ""
}

// Item is one Zotero paper, ready to go in.
type Item struct {
	Paper lib.Paper // title, authors, year, venue, doi, arxiv, abstract, tags, added
	PDF   string    // its pdf on disk; "" for none
	Size  int64     // of the pdf
	Extra int       // more pdfs it has, left out
	Gone  int       // pdfs Zotero lists but has no file for
	Notes string    // markdown, "" for none
}

// Data is what a Zotero library holds.
type Data struct {
	Dir         string
	Items       []*Item // oldest first
	Collections int
	Highlights  int
	Notes       int // child notes
}

// Read reads the Zotero library in dir.
func Read(dir string) (*Data, error) {
	db, err := sqlite.Open(filepath.Join(dir, "zotero.sqlite"))
	if err != nil {
		return nil, fmt.Errorf("zotero: %v", err)
	}
	defer db.Close()
	return read(dir, db)
}

const live = "not in (select itemID from deletedItems)"

func read(dir string, db *sqlite.DB) (*Data, error) {
	var items []struct {
		ID    int
		Key   string
		Added string
	}
	var fields []struct {
		ID   int
		K, V string
	}
	var creators []struct {
		ID                int
		First, Last, Role string
	}
	var atts []struct {
		ID, Parent, Mode       int
		Key, Type, Path, Added string
	}
	var colls []struct {
		ID, Parent int
		Name       string
	}
	var collItems []struct{ C, ID int }
	var tags []struct {
		ID, Type int
		Name     string
	}
	var notes []struct {
		Parent int
		Note   string
	}
	var annots []struct {
		Att                 int
		Text, Comment, Page string
	}
	qs := []struct {
		sql string
		out any
	}{
		{`select i.itemID id, i.key, i.dateAdded added from items i join itemTypes t using(itemTypeID)
			where t.typeName not in ('attachment', 'note', 'annotation') and i.itemID ` + live +
			` order by i.dateAdded, i.itemID`, &items},
		{`select d.itemID id, f.fieldName k, v.value v from itemData d join fieldsCombined f using(fieldID)
			join itemDataValues v using(valueID)`, &fields},
		{`select ic.itemID id, c.firstName first, c.lastName last, ct.creatorType role from itemCreators ic
			join creators c using(creatorID) join creatorTypes ct using(creatorTypeID)
			order by ic.itemID, ic.orderIndex`, &creators},
		{`select a.itemID id, a.parentItemID parent, a.linkMode mode, i.key, a.contentType type, a.path, i.dateAdded added
			from itemAttachments a join items i using(itemID) where a.itemID ` + live +
			` order by i.dateAdded, a.itemID`, &atts},
		{`select collectionID id, parentCollectionID parent, collectionName name from collections
			where collectionID not in (select collectionID from deletedCollections)`, &colls},
		{`select collectionID c, itemID id from collectionItems`, &collItems},
		{`select it.itemID id, it.type, t.name from itemTags it join tags t using(tagID)`, &tags},
		{`select parentItemID parent, note from itemNotes where parentItemID is not null and itemID ` + live, &notes},
		{`select parentItemID att, text, comment, pageLabel page from itemAnnotations where itemID ` + live +
			` order by parentItemID, sortIndex`, &annots},
	}
	for _, q := range qs {
		if err := db.Query(q.sql, q.out); err != nil {
			return nil, err
		}
	}

	d := &Data{Dir: dir, Collections: len(colls)}
	byID := map[int]*Item{}
	field := map[int]map[string]string{}
	for _, f := range fields {
		if field[f.ID] == nil {
			field[f.ID] = map[string]string{}
		}
		field[f.ID][f.K] = f.V
	}
	for _, it := range items {
		x := &Item{Paper: paper(field[it.ID])}
		x.Paper.Added, _, _ = strings.Cut(it.Added, " ")
		byID[it.ID] = x
		d.Items = append(d.Items, x)
	}

	names := map[int][]string{}
	roles := map[int][]string{}
	for _, c := range creators {
		if byID[c.ID] == nil {
			continue
		}
		n := strings.TrimSpace(c.First + " " + c.Last)
		if c.Role == "author" {
			names[c.ID] = append(names[c.ID], n)
		} else {
			roles[c.ID] = append(roles[c.ID], n) // editors, when there is no author
		}
	}
	for id, x := range byID {
		ns := names[id]
		if len(ns) == 0 {
			ns = roles[id]
		}
		x.Paper.Authors = strings.Join(ns, "; ")
	}

	// Pdfs: the oldest one that is on disk is the paper.
	attParent := map[int]*Item{}
	for _, a := range atts {
		if a.Type != "application/pdf" && !strings.HasSuffix(strings.ToLower(a.Path), ".pdf") {
			continue
		}
		x := byID[a.Parent]
		if a.Parent == 0 { // a pdf on its own: a paper with no data
			x = &Item{}
			x.Paper.Added, _, _ = strings.Cut(a.Added, " ")
			fname := filepath.Base(strings.TrimPrefix(a.Path, "storage:"))
			name := strings.TrimSuffix(fname, filepath.Ext(fname))
			x.Paper.Title, x.Paper.Authors, x.Paper.Year = lib.Guess(name)
			if t := plain(field[a.ID]["title"]); t != "" && t != fname && t != name && !strings.Contains(t, "PDF") {
				x.Paper.Title = t // a real title, not the file name or "Full Text PDF"
			}
			d.Items = append(d.Items, x)
		}
		if x == nil {
			continue
		}
		attParent[a.ID] = x
		p := file(dir, a.Key, a.Path)
		fi, err := os.Stat(p)
		switch {
		case p == "" || err != nil || !fi.Mode().IsRegular():
			x.Gone++
		case x.PDF == "":
			x.PDF, x.Size = p, fi.Size()
		default:
			x.Extra++
		}
	}

	// Collections become nested tags, Zotero's own tags plain ones.
	// Automatic tags (keywords from the publisher) are left out.
	parent := map[int]int{}
	cname := map[int]string{}
	for _, c := range colls {
		parent[c.ID], cname[c.ID] = c.Parent, tagName(c.Name)
	}
	var path func(id, depth int) string
	path = func(id, depth int) string {
		if p := parent[id]; p != 0 && cname[p] != "" && depth < 20 {
			return path(p, depth+1) + "/" + cname[id]
		}
		return cname[id]
	}
	tagsOf := map[*Item][]string{}
	for _, ci := range collItems {
		x := byID[ci.ID]
		if x == nil {
			x = attParent[ci.ID] // a lone pdf in a collection
		}
		if x != nil && cname[ci.C] != "" {
			tagsOf[x] = append(tagsOf[x], path(ci.C, 0))
		}
	}
	for _, t := range tags {
		x := byID[t.ID]
		if x == nil {
			x = attParent[t.ID]
		}
		if x != nil && t.Type == 0 && tagName(t.Name) != "" {
			tagsOf[x] = append(tagsOf[x], tagName(t.Name))
		}
	}
	for x, ts := range tagsOf {
		x.Paper.Tags = leaves(ts)
	}

	// Notes and highlights become the paper's notes file.
	md := map[*Item][]string{}
	for _, n := range notes {
		if x := byID[n.Parent]; x != nil {
			md[x] = append(md[x], markdown(n.Note))
			d.Notes++
		}
	}
	hl := map[*Item][]string{}
	for _, a := range annots {
		x := attParent[a.Att]
		if x == nil || a.Text == "" && a.Comment == "" {
			continue
		}
		var s string
		if a.Text != "" {
			s = "> " + strings.Join(strings.Fields(a.Text), " ")
			if a.Page != "" {
				s += " (p. " + a.Page + ")"
			}
		}
		if a.Comment != "" {
			s = strings.TrimSpace(s + "\n\n" + a.Comment)
		}
		hl[x] = append(hl[x], s)
		d.Highlights++
	}
	for _, x := range d.Items {
		parts := md[x]
		if len(hl[x]) > 0 {
			parts = append(parts, "## Highlights\n\n"+strings.Join(hl[x], "\n\n"))
		}
		if len(parts) > 0 {
			x.Notes = "# " + x.Paper.Title + "\n\n" + strings.Join(parts, "\n\n") + "\n"
		}
	}
	return d, nil
}

// leaves are the tags sorted, without repeats, and without a tag whose
// subtag is there too: ecological/fish says ecological already.
func leaves(ts []string) []string {
	sort.Strings(ts)
	var out []string
	for i, t := range ts {
		if slices.ContainsFunc(ts[i+1:], func(u string) bool { return u == t || strings.HasPrefix(u, t+"/") }) {
			continue
		}
		out = append(out, t)
	}
	return out
}

// file is where an attachment's file is: storage:x.pdf sits in
// storage/KEY/, a linked file is an absolute path.
func file(dir, key, path string) string {
	if rest, ok := strings.CutPrefix(path, "storage:"); ok {
		return filepath.Join(dir, "storage", key, rest)
	}
	if filepath.IsAbs(path) {
		return path
	}
	return "" // relative to a base folder (attachments:) or a link
}

var (
	tagRe   = regexp.MustCompile(`<[^>]*>`)
	arxivRe = regexp.MustCompile(`(?i)arxiv(?:\.org/(?:abs|pdf)/|[.:]\s*)([0-9]{4}\.[0-9]{4,5})`)
)

// paper is a paper's data from its Zotero fields.
func paper(f map[string]string) lib.Paper {
	p := lib.Paper{
		Title:    plain(f["title"]),
		DOI:      f["DOI"],
		Abstract: strings.TrimPrefix(plain(f["abstractNote"]), "Abstract "), // a publisher's heading
	}
	if y := f["date"]; len(y) >= 4 && y[:4] != "0000" {
		p.Year = y[:4]
	}
	for _, k := range []string{"publicationTitle", "proceedingsTitle", "conferenceName", "bookTitle",
		"university", "institution", "repository", "websiteTitle", "publisher"} {
		if f[k] != "" {
			p.Venue = plain(f[k])
			break
		}
	}
	for _, s := range []string{f["url"], f["DOI"], f["extra"]} {
		if m := arxivRe.FindStringSubmatch(s); m != nil {
			p.Arxiv = m[1]
			break
		}
	}
	return p
}

// plain is rich text (<i>Phragmites</i>, CO<sub>2</sub>) as plain text.
func plain(s string) string {
	return strings.Join(strings.Fields(html.UnescapeString(tagRe.ReplaceAllString(s, ""))), " ")
}

// tagName is a Zotero name as a raf tag: lowercase, dashes for spaces,
// and no , or / (Spur DIke: spur-dike).
func tagName(s string) string {
	s = strings.NewReplacer(",", " ", "/", " ").Replace(strings.ToLower(s))
	return strings.Join(strings.Fields(s), "-")
}

var (
	blockRe = regexp.MustCompile(`(?i)</?(p|div|br|li|ul|ol|blockquote|h[1-6])\b[^>]*>`)
	headRe  = regexp.MustCompile(`(?i)<h([1-6])\b[^>]*>`)
	liRe    = regexp.MustCompile(`(?i)<li\b[^>]*>`)
	boldRe  = regexp.MustCompile(`(?i)</?(strong|b)>`)
	itRe    = regexp.MustCompile(`(?i)</?(em|i)>`)
	blankRe = regexp.MustCompile(`\n{3,}`)
)

// markdown is a Zotero note (html) as rough markdown.
func markdown(s string) string {
	s = headRe.ReplaceAllStringFunc(s, func(m string) string {
		n, _ := strconv.Atoi(m[2:3])
		return "\n\n" + strings.Repeat("#", n+1) + " " // under the paper's # title
	})
	s = liRe.ReplaceAllString(s, "\n- ")
	s = boldRe.ReplaceAllString(s, "**")
	s = itRe.ReplaceAllString(s, "_")
	s = blockRe.ReplaceAllStringFunc(s, func(m string) string {
		if strings.HasPrefix(strings.ToLower(m), "<br") {
			return "\n"
		}
		return "\n\n"
	})
	s = html.UnescapeString(tagRe.ReplaceAllString(s, ""))
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
	}
	return strings.TrimSpace(blankRe.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
}

// Report is what an import did.
type Report struct {
	Added  int   // papers put in the library
	NoPDF  int   // of them, papers with no pdf
	Have   int   // left out: already in the library
	Twice  int   // left out: the same pdf as one before
	Failed int   // left out: could not copy or write
	Err    error // the first failure
}

// Import copies the items into the library. Papers already there (same
// pdf, DOI or title) are left out, so importing again only brings what is
// new. Among the items only the pdf counts: Zotero has papers with one
// title in two parts, and wrong DOIs. step is called after each item.
func Import(l *lib.Library, items []*Item, have []*lib.Paper, step func(done int)) Report {
	var r Report
	hashes, dois, titles := map[string]bool{}, map[string]bool{}, map[string]bool{}
	mine := map[string]bool{} // pdfs this import brought
	for _, p := range have {
		hashes[p.Hash] = p.Hash != ""
		dois[strings.ToLower(p.DOI)] = p.DOI != ""
		titles[lib.TitleKey(p.Title)] = lib.TitleKey(p.Title) != ""
	}
	for i, x := range items {
		step(i)
		p := x.Paper
		h := ""
		if x.PDF != "" {
			var err error
			if h, err = lib.HashFile(x.PDF); err != nil {
				r.fail(err)
				continue
			}
		}
		if mine[h] {
			r.Twice++
			continue
		}
		if hashes[h] || dois[strings.ToLower(p.DOI)] || titles[lib.TitleKey(p.Title)] {
			r.Have++
			continue
		}
		if err := l.Add(&p, x.PDF, false); err != nil {
			r.fail(err)
			continue
		}
		mine[p.Hash] = p.Hash != ""
		r.Added++
		if x.PDF == "" {
			r.NoPDF++
		}
		if x.Notes != "" {
			if err := os.WriteFile(l.NotesPath(p.Name), []byte(x.Notes), 0o644); err != nil {
				r.fail(err)
			}
		}
	}
	step(len(items))
	return r
}

func (r *Report) fail(err error) {
	r.Failed++
	if r.Err == nil {
		r.Err = err
	}
}
