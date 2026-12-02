package ui

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"raf/internal/config"
	"raf/internal/find"
	"raf/internal/lib"
	"raf/internal/term"
)

func TestWrap(t *testing.T) {
	got := wrap("Flow and Transport in Regions with Aquatic Vegetation", 20)
	want := []string{"Flow and Transport", "in Regions with", "Aquatic Vegetation"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q", got)
	}
	if got := wrap("abcdefghij", 4); !reflect.DeepEqual(got, []string{"abcd", "efgh", "ij"}) {
		t.Errorf("long word: %q", got)
	}
	if got := wrap("日本", 1); len(got) != 2 {
		t.Errorf("wide on narrow: %q", got)
	}
}

func TestTagTree(t *testing.T) {
	ps := []*lib.Paper{
		{Tags: []string{"flow/vegetation", "flow/vegetation/rigid"}},
		{Tags: []string{"flow-x"}},
		{Tags: []string{"flow"}},
		{},
	}
	var got []string
	for _, r := range tagTree(ps) {
		got = append(got, strings.Repeat(" ", r.depth)+r.tag+":"+string(rune('0'+r.n)))
	}
	want := []string{"flow:2", " flow/vegetation:1", "  flow/vegetation/rigid:1", "flow-x:1", ":1"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestEditTags(t *testing.T) {
	tags := editTags([]string{"a", "b"}, "c")
	tags = editTags(tags, "-a")
	tags = editTags(tags, "b")
	if !reflect.DeepEqual(tags, []string{"c", "b"}) {
		t.Errorf("got %q", tags)
	}
}

func TestComplete(t *testing.T) {
	words := func() []string { return []string{"flow/vegetation", "flow/vegetation/rigid", "review"} }
	v := &inputView{text: []rune("review, fl"), words: words}
	v.complete()
	if string(v.text) != "review, flow/vegetation" {
		t.Errorf("common part: %q", string(v.text))
	}
	v.text = []rune("-rev")
	v.complete()
	if string(v.text) != "-review, " {
		t.Errorf("one match: %q", string(v.text))
	}
	v.text = []rune("x, review")
	v.complete()
	if string(v.text) != "x, review, " {
		t.Errorf("whole word: %q", string(v.text))
	}
}

func TestMatches(t *testing.T) {
	p := &lib.Paper{Title: "Flow and Transport", Authors: "Heidi M. Nepf", Year: "2012", PDF: "x.pdf",
		Tags: []string{"flow/vegetation", "review"}, Status: lib.Reading, Tier: lib.Epic, Rating: 4, Star: true}
	notes := func() string { return "Read with Ghisalberti" }
	for q, want := range map[string]bool{
		"": true, "nepf 2012": true, "VEG nepf": true, "nepf 1999": false, "ghisalberti": true,
		"#flow": true, "#veg": true, "#flow/veg": true, "#rev": true, "#trans": false, "#": true,
		"@nepf": true, "@flow": false,
		"y:2012": true, "y:201": true, "y:2010-2015": true, "y:2013-": false, "y:-2012": true, "y:2010-20": true, "y:1999": false,
		"is:reading": true, "is:read": false, "is:rea": true, "is:epic": true, "is:star": true, "is:missing": false, "is:": true,
		"r:4": true, "r:5": false, "r:": true,
	} {
		mode := config.Tier
		if strings.HasPrefix(q, "r:") {
			mode = config.Stars
		}
		if got := matches(p, parseQuery(q), mode, notes); got != want {
			t.Errorf("%q: got %v", q, got)
		}
	}
}

func TestSearchable(t *testing.T) {
	if got := searchable("Vegeta-\nTION ﬂow"); got != "vegetation flow" {
		t.Errorf("got %q", got)
	}
}

func TestWindow(t *testing.T) {
	s := strings.Repeat("aaa ", 50) + "flow " + strings.Repeat("bbb ", 50)
	got := window(s, "flow", 60)
	if !strings.Contains(got, "flow") || len(got) > 70 || !strings.HasPrefix(got, "… ") || !strings.HasSuffix(got, " …") {
		t.Errorf("got %q", got)
	}
}

func TestHighlight(t *testing.T) {
	l := highlight("Flow over flow", []string{"flow"})
	if len(l) != 3 || l[0].Text != "Flow" || l[0].St.FG != cGold || l[1].St.FG != 0 || l[2].Text != "flow" {
		t.Errorf("got %+v", l)
	}
}

func TestClipPaths(t *testing.T) {
	t.Setenv("HOME", "/home/u")
	got := clipPaths("file:///tmp/a%20b.pdf\n'~/x.pdf'\n\nrelative.pdf\n  /abs/dir/  ")
	want := []string{"/tmp/a b.pdf", "/home/u/x.pdf", "/abs/dir"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q", got)
	}
}

func TestRealPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DOWNLOAD_DIR", "")
	if got := realPath("$XDG_DOWNLOAD_DIR"); got != filepath.Join(home, "Downloads") {
		t.Errorf("no user-dirs: %q", got)
	}
	os.MkdirAll(filepath.Join(home, ".config"), 0o755)
	os.WriteFile(filepath.Join(home, ".config/user-dirs.dirs"), []byte("# x\nXDG_DOWNLOAD_DIR=\"$HOME/files/downloads\"\n"), 0o644)
	if got := realPath("$XDG_DOWNLOAD_DIR"); got != filepath.Join(home, "files/downloads") {
		t.Errorf("user-dirs: %q", got)
	}
	if got := realPath("~/a/"); got != filepath.Join(home, "a") {
		t.Errorf("tilde: %q", got)
	}
	c := config.Config{Ignore: []string{"~/old", "/tmp/x.pdf"}}
	for f, want := range map[string]bool{filepath.Join(home, "old/a.pdf"): true, filepath.Join(home, "older.pdf"): false,
		"/tmp/x.pdf": true, "/tmp/y.pdf": false} {
		if ignored(c, f) != want {
			t.Errorf("ignored %q: want %v", f, want)
		}
	}
}

func TestSameAs(t *testing.T) {
	a := &App{papers: []*lib.Paper{
		{Name: "a", Hash: "h1", Title: "Mixing layers in flows", PDF: "a.pdf"},
		{Name: "b", DOI: "10.1/B", Title: "Flow and transport in canopies"},
	}}
	for _, c := range []struct {
		p         lib.Paper
		name, why string
	}{
		{lib.Paper{Hash: "h1"}, "a", "same file"},
		{lib.Paper{DOI: "10.1/b", Title: "Mixing layers in flows"}, "b", "same DOI"},
		{lib.Paper{Title: "Mixing Layers in Flows!"}, "a", "same title"},
		{lib.Paper{Title: "Short"}, "", ""},
	} {
		q, why := a.sameAs(&c.p)
		name := ""
		if q != nil {
			name = q.Name
		}
		if name != c.name || why != c.why {
			t.Errorf("%+v: got %q (%s)", c.p, name, why)
		}
	}
}

func TestFindRows(t *testing.T) {
	files := []find.File{
		{Path: "/h/docs/classes/bio/a.pdf", Likely: true}, {Path: "/h/docs/classes/bio/b.pdf"},
		{Path: "/h/docs/classes/chem/c.pdf"}, {Path: "/h/docs/x.pdf", Likely: true},
		{Path: "/h/phd/only/deep/p.pdf", Likely: true}, {Path: "/t/z.pdf"},
	}
	show := func(rows []findRow) []string {
		var out []string
		for _, r := range rows {
			out = append(out, fmt.Sprintf("%s %d/%d", r.name, r.likely, r.n))
		}
		return out
	}
	if got := show(findRows([]string{"/h", "/t"}, "", files)); !reflect.DeepEqual(got, []string{"/h 3/5", "/t 0/1"}) {
		t.Errorf("roots %q", got)
	}
	want := []string{"docs 2/4", "phd/only/deep 1/1"}
	if got := show(findRows(nil, "/h", files)); !reflect.DeepEqual(got, want) {
		t.Errorf("home %q", got)
	}
	want = []string{"classes 1/3", "x.pdf 1/1"}
	if got := show(findRows(nil, "/h/docs", files)); !reflect.DeepEqual(got, want) {
		t.Errorf("docs %q", got)
	}
}

func TestFoil(t *testing.T) {
	p := &lib.Paper{Name: "x", Title: "Flow and transport in canopies", Star: true,
		Status: lib.Reading, Tier: lib.Legendary}
	a := &App{fx: true, now: 10}
	if l := a.title(p, p.Title, term.Plain, 0); len(l) != 1 || a.next != 0 {
		t.Errorf("at rest: %d segments, next %v", len(l), a.next)
	}
	a.begin(&a.juice.shine, []*lib.Paper{p}) // just starred: a sweep at once
	if l := a.title(p, p.Title, term.Plain, 0); a.next != tick || l[0].St.BG != 0 {
		t.Errorf("just starred: next %v, first %+v", a.next, l[0])
	}
	a.now += 0.6
	if l := a.title(p, p.Title, term.Plain, 0); len(l) < 3 {
		t.Errorf("sweeping: %d segments", len(l))
	}
	a.next = 0
	a.now += float64(len(p.Title)+2*foilBand) / foilSpeed // swept once, and done
	if l := a.title(p, p.Title, term.Plain, 0); len(l) != 1 || a.next != 0 {
		t.Errorf("after: %d segments, next %v", len(l), a.next)
	}
}

func TestFire(t *testing.T) {
	a := &App{fx: true, now: 10} // StreakFire 0: even no streak burns
	a.statsLines(60, a.now, true)
	if a.next != tick {
		t.Errorf("opening: next %v", a.next)
	}
	a.next, a.now = 0, 10+fireFor
	still := a.statsLines(60, 10, true)
	a.now += 5
	if again := a.statsLines(60, 10, true); a.next != 0 || !reflect.DeepEqual(again, still) {
		t.Errorf("after the burn: next %v, still %v", a.next, reflect.DeepEqual(again, still))
	}
	if a.statsLines(60, math.Inf(-1), false); a.next != 0 {
		t.Errorf("preview: next %v", a.next)
	}
}

func TestSixelBits(t *testing.T) {
	if !sixelIn("62;4;22") || sixelIn("6") || sixelIn("62;41") {
		t.Error("sixelIn")
	}
	if pixelWidth("\x1bP0;1;0q\"1;1;178;252#0;2;0;0;0") != 178 {
		t.Error("pixelWidth")
	}
}

func TestSwitchRatingSystem(t *testing.T) {
	a := &App{cfg: config.Default(), t: &term.Term{H: 24}, lib: &lib.Library{Root: t.TempDir()}}
	if err := a.lib.Init(); err != nil {
		t.Fatal(err)
	}
	p := &lib.Paper{Name: "paper", Tier: lib.Common, Rating: 2, Star: true}
	v := &listView{items: []*lib.Paper{p}}
	v.Key(a, "5")
	v.Key(a, "+")
	if p.Tier != lib.Uncommon || p.Rating != 2 || matches(p, parseQuery("r:2"), a.cfg.RatingSystem, nil) {
		t.Fatal("tier mode must only use the tier")
	}
	a.cfg.RatingSystem = config.Stars
	v.Key(a, "+")
	v.Key(a, "4")
	if p.Tier != lib.Uncommon || p.Rating != 4 || matches(p, parseQuery("is:uncommon"), a.cfg.RatingSystem, nil) {
		t.Fatal("stars mode must only use the score")
	}
	a.cfg.RatingSystem = config.Grade
	v.Key(a, "4")
	if p.Rating != 0 {
		t.Fatal("repeating the existing score should clear it")
	}
	v.Key(a, "5")
	papers, errs := a.lib.Scan()
	if len(errs) > 0 || len(papers) != 1 || papers[0].Rating != 5 || papers[0].Tier != lib.Uncommon || !papers[0].Star {
		t.Fatalf("stored paper after switching modes: %v, %v", papers, errs)
	}
}

func TestLineageControls(t *testing.T) {
	a := &App{cfg: config.Default(), t: &term.Term{H: 24}, lib: &lib.Library{Root: t.TempDir()}}
	if err := a.lib.Init(); err != nil {
		t.Fatal(err)
	}
	p := &lib.Paper{Name: "paper", Tier: lib.Rare, Rating: 4}
	v := &listView{items: []*lib.Paper{p}}
	for _, mode := range []config.RatingSystem{config.Tier, config.Stars, config.Grade} {
		a.cfg.RatingSystem = mode
		for _, want := range []bool{true, false} {
			v.Key(a, "L")
			ps, errs := a.lib.Scan()
			if len(errs) > 0 || len(ps) != 1 {
				t.Fatalf("scan: %v, %v", ps, errs)
			}
			if q := ps[0]; q.Tier != lib.Rare || q.Rating != 4 || q.Lineage != want || matches(q, parseQuery("is:lineage"), mode, nil) != want {
				t.Fatalf("%s: %+v", mode, q)
			}
		}
	}
	a.cfg.RatingSystem = config.Tier
	p.Tier = lib.Common
	for _, step := range []struct {
		key     string
		tier    lib.Tier
		lineage bool
	}{
		{"-", lib.Poor, false}, {"-", lib.Poor, true}, {"-", lib.Poor, true}, {"+", lib.Poor, false}, {"+", lib.Common, false},
	} {
		v.Key(a, step.key)
		if p.Tier != step.tier || p.Lineage != step.lineage {
			t.Fatalf("%s: %+v", step.key, p)
		}
	}
	p.Tier = lib.Legendary
	v.Key(a, "+")
	if p.Tier != lib.Legendary || p.Lineage {
		t.Fatal("raised beyond Legendary")
	}
}
