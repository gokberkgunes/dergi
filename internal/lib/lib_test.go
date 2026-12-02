package lib

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func newLib(t *testing.T) *Library {
	Today = func() string { return "2026-11-30" }
	l := &Library{Root: t.TempDir()}
	if err := l.Init(); err != nil {
		t.Fatal(err)
	}
	return l
}

func put(t *testing.T, path, data string) {
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func scan(t *testing.T, l *Library) []*Paper {
	ps, errs := l.Scan()
	if len(errs) > 0 {
		t.Fatalf("scan: %v", errs)
	}
	return ps
}

func TestNewPDFGetsRaf(t *testing.T) {
	l := newLib(t)
	put(t, filepath.Join(l.PDFDir(), "nepf2012-flow-and-transport.pdf"), "pdf one")
	put(t, filepath.Join(l.PDFDir(), ".hidden.pdf"), "x")
	put(t, filepath.Join(l.PDFDir(), "notes.txt"), "x")
	ps := scan(t, l)
	if len(ps) != 1 {
		t.Fatalf("got %d papers", len(ps))
	}
	p := ps[0]
	if p.Title != "Flow and transport" || p.Authors != "Nepf" || p.Year != "2012" || p.Added != "2026-11-30" || p.Tier != Common {
		t.Errorf("guessed %+v", p)
	}
	if len(p.Hash) != 32 || p.PDF == "" {
		t.Errorf("hash %q pdf %q", p.Hash, p.PDF)
	}
	raf := read(t, l.RafPath(p.Name))
	for _, k := range Fields {
		if !strings.Contains(raf, "\n"+k+" =") && !strings.HasPrefix(raf, k+" =") {
			t.Errorf("new .raf misses %s:\n%s", k, raf)
		}
	}
}

func TestEditKeepsLines(t *testing.T) {
	l := newLib(t)
	put(t, filepath.Join(l.PDFDir(), "x.pdf"), "pdf")
	put(t, l.RafPath("x"), "# my comment\ntitle = Old\nurl = https://example.com\ntier = rare\ntier = epic\n")
	p := scan(t, l)[0]
	if p.Tier != Epic || p.Title != "Old" {
		t.Fatalf("parsed %+v", p)
	}
	p.Tier = Legendary
	p.Tags = []string{"flow/vegetation", "review"}
	if err := l.Save(p, "tier", "tags"); err != nil {
		t.Fatal(err)
	}
	h, _ := HashFile(filepath.Join(l.PDFDir(), "x.pdf")) // given at the scan
	want := "# my comment\ntitle = Old\nurl = https://example.com\ntier = legendary\nhash = " + h + "\ntags = flow/vegetation, review\n"
	if got := read(t, l.RafPath("x")); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestBadLine(t *testing.T) {
	l := newLib(t)
	put(t, filepath.Join(l.PDFDir(), "x.pdf"), "pdf")
	put(t, l.RafPath("x"), "title = Fine\ntier = shiny\nrating = 4\nwhat\n")
	ps, errs := l.Scan()
	if len(errs) != 1 || errs[0].Error() != "bad x.raf line 2: tier" {
		t.Fatalf("errs %v", errs)
	}
	if p := ps[0]; p.Title != "Fine" || p.Rating != 4 || p.Tier != Common {
		t.Errorf("good lines should still count: %+v", p)
	}
}

func TestRenamedPDFFindsItsData(t *testing.T) {
	l := newLib(t)
	put(t, filepath.Join(l.PDFDir(), "old.pdf"), "same bytes")
	p := scan(t, l)[0]
	p.Star = true
	if err := l.Save(p, "star"); err != nil {
		t.Fatal(err)
	}
	put(t, l.NotesPath("old"), "# notes\n")
	// renamed in lf:
	if err := os.Rename(filepath.Join(l.PDFDir(), "old.pdf"), filepath.Join(l.PDFDir(), "new.pdf")); err != nil {
		t.Fatal(err)
	}
	ps := scan(t, l)
	if len(ps) != 1 || ps[0].Name != "new" || !ps[0].Star || ps[0].PDF == "" {
		t.Fatalf("got %+v", ps)
	}
	if read(t, l.NotesPath("new")) != "# notes\n" {
		t.Error("notes did not follow")
	}
	if _, err := os.Stat(l.RafPath("old")); err == nil {
		t.Error("old .raf still there")
	}
}

func TestGonePDFStaysListed(t *testing.T) {
	l := newLib(t)
	put(t, l.RafPath("gone"), "title = Gone\nhash = abc\n")
	ps := scan(t, l)
	if len(ps) != 1 || ps[0].PDF != "" || ps[0].Title != "Gone" {
		t.Fatalf("got %+v", ps)
	}
}

func TestGuess(t *testing.T) {
	for in, want := range map[string][3]string{
		"Nepf - 2012 - Flow and Transport in Regions with Aquatic Vegetation": {"Flow and Transport in Regions with Aquatic Vegetation", "Nepf", "2012"},
		"Ghisalberti and Nepf - 2002 - Mixing layers":                         {"Mixing layers", "Ghisalberti; Nepf", "2002"},
		"vaswani2017-attention-is-all-you-need":                               {"Attention is all you need", "Vaswani", "2017"},
		"some_paper-2009_final":                                               {"some paper 2009 final", "", "2009"},
		"x12345":                                                              {"x12345", "", ""},
	} {
		ti, au, y := Guess(in)
		if got := [3]string{ti, au, y}; got != want {
			t.Errorf("Guess(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPaperHelpers(t *testing.T) {
	p := &Paper{Authors: "Nepf, Heidi M.; Ghisalberti, Marco", Tags: SplitTags(" flow/vegetation/, review,, flow/vegetation ")}
	if p.FirstAuthor() != "Nepf" {
		t.Error(p.FirstAuthor())
	}
	if !reflect.DeepEqual(p.Tags, []string{"flow/vegetation", "review"}) {
		t.Error(p.Tags)
	}
	if !p.HasTag("flow") || !p.HasTag("flow/vegetation") || p.HasTag("flo") || p.HasTag("vegetation") {
		t.Error("HasTag")
	}
	p.LogOpen("2026-11-29")
	p.LogOpen("2026-11-30")
	p.LogOpen("2026-11-30")
	if p.LastOpened() != "2026-11-30" || len(p.Opened) != 2 {
		t.Error(p.Opened)
	}
	for in, want := range map[string]string{"Heidi M. Nepf": "Nepf", "Chen et al.": "Chen", "Ghisalberti; Nepf": "Ghisalberti", "": ""} {
		if got := (&Paper{Authors: in}).FirstAuthor(); got != want {
			t.Errorf("FirstAuthor(%q) = %q, want %q", in, got, want)
		}
	}
	if Poor.String() != "poor" || Tiers[len(Tiers)-1] != Legendary || Tier(0) != Common || Read.Next() != Unread {
		t.Error("tiers or status")
	}
}

func TestFileName(t *testing.T) {
	for _, c := range []struct{ authors, year, title, want string }{
		{"Marco Ghisalberti; Heidi M. Nepf", "2002", "Mixing layers and coherent structures in vegetated aquatic flows",
			"ghisalberti2002-mixing-layers-and-coherent-structures"},
		{"Paweł M. Rowiński", "2018", "Don't panic: CO2 & k–ε", "rowinski2018-dont-panic-co2-k"},
		{"Sean O’Connor et al.", "", "Flow", "oconnor-flow"},
		{"", "2002", "A b", "2002-a-b"},
		{"", "", "", "paper"},
	} {
		p := &Paper{Authors: c.authors, Year: c.year, Title: c.title}
		if got := FileName(p); got != c.want {
			t.Errorf("%q: got %q, want %q", c.title, got, c.want)
		}
	}
}

func TestFreeName(t *testing.T) {
	l := newLib(t)
	put(t, filepath.Join(l.PDFDir(), "x.pdf"), "")
	if got := l.FreeName("x"); got != "x-2" {
		t.Errorf("got %q", got)
	}
	put(t, l.RafPath("x-2"), "")
	if got := l.FreeName("x"); got != "x-3" {
		t.Errorf("got %q", got)
	}
}

func TestAdd(t *testing.T) {
	l := newLib(t)
	src := filepath.Join(t.TempDir(), "Nepf - 2012 - Flow.pdf")
	put(t, src, "%PDF")
	p := &Paper{Title: "Flow and transport", Authors: "Heidi M. Nepf", Year: "2012"}
	if err := l.Add(p, src, false); err != nil {
		t.Fatal(err)
	}
	h, _ := HashFile(src)
	if p.Name != "nepf2012-flow-and-transport" || p.Hash != h || p.Added != "2026-11-30" {
		t.Errorf("got %+v", p)
	}
	ps := scan(t, l)
	if len(ps) != 1 || ps[0].Title != "Flow and transport" || ps[0].PDF == "" {
		t.Errorf("scan: %+v", ps)
	}
	if _, err := os.Stat(src); err != nil {
		t.Error("the source is gone: Add copies")
	}
}

func TestMoveRenameTrash(t *testing.T) {
	l := newLib(t)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	src := filepath.Join(t.TempDir(), "x.pdf")
	put(t, src, "%PDF")
	p := &Paper{Title: "Flow", Authors: "Nepf", Year: "2012"}
	if err := l.Add(p, src, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(src); err == nil {
		t.Error("moved, but the source is still there")
	}
	put(t, l.NotesPath(p.Name), "# Flow\n")
	if err := l.Rename(p, "nepf2012-flow-and-more"); err != nil {
		t.Fatal(err)
	}
	ps := scan(t, l)
	if len(ps) != 1 || ps[0].Name != "nepf2012-flow-and-more" || ps[0].PDF == "" || read(t, l.NotesPath(ps[0].Name)) != "# Flow\n" {
		t.Fatalf("after rename: %+v", ps)
	}
	if err := l.Trash(ps[0]); err != nil {
		t.Fatal(err)
	}
	if ps := scan(t, l); len(ps) != 0 {
		t.Errorf("after trash: %+v", ps)
	}
	files, _ := os.ReadDir(filepath.Join(trashDir(), "files"))
	info := read(t, filepath.Join(trashDir(), "info", "nepf2012-flow-and-more.pdf.trashinfo"))
	if len(files) != 3 || !strings.Contains(info, "Path="+l.PDFDir()+"/nepf2012-flow-and-more.pdf") {
		t.Errorf("trash: %d files, info %q", len(files), info)
	}
}

func TestOldHashIsRedone(t *testing.T) {
	l := newLib(t)
	put(t, filepath.Join(l.PDFDir(), "x.pdf"), "%PDF")
	put(t, l.RafPath("x"), "# mine\nhash = "+strings.Repeat("a", 64)+"\ntitle = X\n")
	ps := scan(t, l)
	h, _ := HashFile(filepath.Join(l.PDFDir(), "x.pdf"))
	if len(ps) != 1 || ps[0].Hash != h || len(h) != 32 {
		t.Fatalf("got %+v", ps)
	}
	if got := read(t, l.RafPath("x")); got != "# mine\nhash = "+h+"\ntitle = X\n" {
		t.Errorf("raf: %q", got)
	}
}

func TestScanGuesser(t *testing.T) {
	l := newLib(t)
	l.Guess = func(pdf string) Paper {
		if strings.HasSuffix(pdf, "/main.pdf") {
			return Paper{Title: "Flow and transport", Authors: "Heidi Nepf", DOI: "10.1/x", Hash: "not this"}
		}
		return Paper{}
	}
	put(t, filepath.Join(l.PDFDir(), "main.pdf"), "%PDF one")
	put(t, filepath.Join(l.PDFDir(), "nepf2012-drag.pdf"), "%PDF two")
	ps := scan(t, l)
	if len(ps) != 2 || ps[0].Title != "Flow and transport" || ps[0].DOI != "10.1/x" || len(ps[0].Hash) != 32 || ps[0].Added != "2026-11-30" {
		t.Errorf("guessed: %+v", ps[0])
	}
	if ps[1].Title != "Drag" || ps[1].Authors != "Nepf" {
		t.Errorf("by name: %+v", ps[1])
	}
}

func TestLegacyHeirloom(t *testing.T) {
	p := &Paper{}
	p.parse([]byte("# provenance\ntier = heirloom\nrating = 4"))
	if p.Err != nil || !p.Lineage || p.Tier != Common || p.Rating != 4 {
		t.Fatalf("%+v", p)
	}
	p.Tier = Rare
	p.set("tier")
	var reloaded Paper
	reloaded.parse([]byte(strings.Join(p.lines, "\n")))
	if !reloaded.Lineage || reloaded.Tier != Rare || reloaded.lines[0] != "# provenance" {
		t.Fatalf("%+v", reloaded)
	}
}
