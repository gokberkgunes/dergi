package zotero

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"raf/internal/lib"
)

// A Zotero library cut down to what Read asks for.
const schema = `
create table items (itemID int, itemTypeID int, key text, dateAdded text);
create table itemTypes (itemTypeID int, typeName text);
create table deletedItems (itemID int);
create table itemData (itemID int, fieldID int, valueID int);
create table fieldsCombined (fieldID int, fieldName text);
create table itemDataValues (valueID int, value text);
create table itemCreators (itemID int, creatorID int, creatorTypeID int, orderIndex int);
create table creators (creatorID int, firstName text, lastName text);
create table creatorTypes (creatorTypeID int, creatorType text);
create table itemAttachments (itemID int, parentItemID int, linkMode int, contentType text, path text);
create table collections (collectionID int, parentCollectionID int, collectionName text);
create table deletedCollections (collectionID int);
create table collectionItems (collectionID int, itemID int);
create table tags (tagID int, name text);
create table itemTags (itemID int, tagID int, type int);
create table itemNotes (itemID int, parentItemID int, note text);
create table itemAnnotations (itemID int, parentItemID int, text text, comment text, pageLabel text, sortIndex text);

insert into itemTypes values (1, 'journalArticle'), (2, 'attachment'), (3, 'note'), (4, 'annotation');
insert into fieldsCombined values (1, 'title'), (2, 'date'), (3, 'DOI'), (4, 'publicationTitle'), (5, 'url');
insert into creatorTypes values (1, 'author'), (2, 'editor');

-- 1: a paper with two pdfs (one missing), collections, tags, a note, a highlight
insert into items values (1, 1, 'P1', '2024-01-02 10:00:00');
insert into itemDataValues values (1, 'Mixing layers and coherent structures in <i>vegetated</i> aquatic flows'),
	(2, '2002-00-00 2002'), (3, '10.1/x'), (4, 'Geophysical Research Letters');
insert into itemData values (1, 1, 1), (1, 2, 2), (1, 3, 3), (1, 4, 4);
insert into creators values (1, 'Marco', 'Ghisalberti'), (2, 'Heidi M.', 'Nepf');
insert into itemCreators values (1, 2, 1, 1), (1, 1, 1, 0);
insert into items values (2, 2, 'A2', '2024-01-02 10:00:01'), (3, 2, 'A3', '2024-01-02 10:00:02');
insert into itemAttachments values (2, 1, 0, 'application/pdf', 'storage:a.pdf'), (3, 1, 0, 'application/pdf', 'storage:gone.pdf');
insert into collections values (1, null, 'Ecological'), (2, 1, 'Fish'), (3, null, 'Gone');
insert into deletedCollections values (3);
insert into collectionItems values (1, 1), (2, 1), (3, 1);
insert into tags values (1, 'River dynamics'), (2, 'Turbulence');
insert into itemTags values (1, 1, 0), (1, 2, 1);
insert into items values (4, 3, 'N4', '2024-01-02 10:00:03');
insert into itemNotes values (4, 1, '<div><h1>Idea</h1><p>Use <b>this</b>&amp;that</p></div>');
insert into items values (5, 4, 'H5', '2024-01-02 10:00:04');
insert into itemAnnotations values (5, 2, 'a key
line', 'why', '3', '00001');

-- 6: a paper with no pdf; 7: one in the bin
insert into items values (6, 1, 'P6', '2023-05-06 10:00:00'), (7, 1, 'P7', '2023-05-06 10:00:00');
insert into itemDataValues values (5, 'Other'), (6, 'https://arxiv.org/abs/2101.00001'), (7, 'Binned');
insert into itemData values (6, 1, 5), (6, 5, 6), (7, 1, 7);
insert into deletedItems values (7);

-- 8: a pdf on its own
insert into items values (8, 2, 'A8', '2025-01-01 10:00:00');
insert into itemAttachments values (8, null, 0, 'application/pdf', 'storage:kim_sujin_2011_phd.pdf');
`

func TestRead(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("no sqlite3")
	}
	dir := t.TempDir()
	if out, err := exec.Command("sqlite3", filepath.Join(dir, "zotero.sqlite"), schema).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, f := range []string{"A2/a.pdf", "A8/kim_sujin_2011_phd.pdf"} {
		os.MkdirAll(filepath.Join(dir, "storage", filepath.Dir(f)), 0o755)
		os.WriteFile(filepath.Join(dir, "storage", f), []byte(f), 0o644)
	}
	d, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Items) != 3 || d.Collections != 2 || d.Highlights != 1 || d.Notes != 1 {
		t.Fatalf("got %d items, %+v", len(d.Items), d)
	}
	other, mixing, kim := d.Items[0], d.Items[1], d.Items[2]
	p := mixing.Paper
	want := lib.Paper{Title: "Mixing layers and coherent structures in vegetated aquatic flows",
		Authors: "Marco Ghisalberti; Heidi M. Nepf", Year: "2002", Venue: "Geophysical Research Letters",
		DOI: "10.1/x", Tags: []string{"ecological/fish", "river-dynamics"}, Added: "2024-01-02"}
	if !reflect.DeepEqual(p, want) {
		t.Errorf("got  %+v\nwant %+v", p, want)
	}
	if !strings.HasSuffix(mixing.PDF, "storage/A2/a.pdf") || mixing.Gone != 1 || mixing.Extra != 0 {
		t.Errorf("pdf %q gone %d extra %d", mixing.PDF, mixing.Gone, mixing.Extra)
	}
	for _, s := range []string{"# Mixing layers", "## Idea", "Use **this**&that", "## Highlights", "> a key line (p. 3)\n\nwhy"} {
		if !strings.Contains(mixing.Notes, s) {
			t.Errorf("notes lack %q:\n%s", s, mixing.Notes)
		}
	}
	if other.Paper.Title != "Other" || other.Paper.Arxiv != "2101.00001" || other.PDF != "" {
		t.Errorf("other: %+v", other)
	}
	if kim.Paper.Title != "kim sujin 2011 phd" || kim.Paper.Year != "2011" || kim.PDF == "" || kim.Paper.Added != "2025-01-01" {
		t.Errorf("lone pdf: %+v", kim)
	}
}

func TestImport(t *testing.T) {
	lib.Today = func() string { return "2026-11-30" }
	l := &lib.Library{Root: t.TempDir()}
	l.Init()
	src := t.TempDir()
	pdf := func(name, data string) string {
		p := filepath.Join(src, name)
		os.WriteFile(p, []byte(data), 0o644)
		return p
	}
	items := []*Item{
		{Paper: lib.Paper{Title: "Flow one", Authors: "A Koken", Year: "2008"}, PDF: pdf("1.pdf", "one"), Notes: "# Flow one\n"},
		{Paper: lib.Paper{Title: "Flow one, again", Authors: "A Koken", Year: "2008"}, PDF: pdf("2.pdf", "one")},
		{Paper: lib.Paper{Title: "Flow one: part 2", Authors: "A Koken", Year: "2008", DOI: "10.1/a"}, PDF: pdf("3.pdf", "two")},
		{Paper: lib.Paper{Title: "Have it", DOI: "10.1/B"}},
		{Paper: lib.Paper{Title: "No pdf"}},
	}
	have := []*lib.Paper{{Title: "Other", DOI: "10.1/b"}}
	steps := 0
	r := Import(l, items, have, func(int) { steps++ })
	if r != (Report{Added: 3, NoPDF: 1, Have: 1, Twice: 1}) || steps != 6 {
		t.Errorf("got %+v, %d steps", r, steps)
	}
	ps, errs := l.Scan()
	if len(ps) != 3 || len(errs) > 0 {
		t.Fatalf("scan: %d papers, %v", len(ps), errs)
	}
	names := []string{ps[0].Name, ps[1].Name, ps[2].Name}
	if !reflect.DeepEqual(names, []string{"koken2008-flow-one", "koken2008-flow-one-part-2", "no-pdf"}) {
		t.Errorf("names %q", names)
	}
	if b, _ := os.ReadFile(l.NotesPath("koken2008-flow-one")); string(b) != "# Flow one\n" {
		t.Errorf("notes %q", b)
	}
	if r := Import(l, items, append(ps, have...), func(int) {}); r.Added != 0 {
		t.Errorf("again: %+v", r)
	}
}

func TestLeaves(t *testing.T) {
	got := leaves([]string{"a/b", "a", "a-x", "c", "c", "a/b/c"})
	if !reflect.DeepEqual(got, []string{"a-x", "a/b/c", "c"}) {
		t.Errorf("got %q", got)
	}
}

func TestTagName(t *testing.T) {
	for in, want := range map[string]string{"Spur DIke": "spur-dike", "AI / ML, misc": "ai-ml-misc", " ": ""} {
		if got := tagName(in); got != want {
			t.Errorf("%q: got %q", in, got)
		}
	}
}

func TestFind(t *testing.T) {
	home := t.TempDir()
	if Find(home) != "" {
		t.Error("found one in an empty home")
	}
	data := filepath.Join(home, "zot data")
	os.MkdirAll(data, 0o755)
	os.WriteFile(filepath.Join(data, "zotero.sqlite"), nil, 0o644)
	prof := filepath.Join(home, ".zotero/zotero/x.default")
	os.MkdirAll(prof, 0o755)
	os.WriteFile(filepath.Join(prof, "prefs.js"), []byte(`user_pref("extensions.zotero.dataDir", "`+data+`");`+"\n"), 0o644)
	if got := Find(home); got != data {
		t.Errorf("got %q", got)
	}
}
