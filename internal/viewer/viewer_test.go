package viewer

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"raf/internal/lib"
)

func db(t *testing.T, path, sql string) {
	os.MkdirAll(filepath.Dir(path), 0o755)
	if out, err := exec.Command("sqlite3", path, sql).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestRead(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("no sqlite3")
	}
	home := t.TempDir()
	db(t, filepath.Join(home, "zathura/bookmarks.sqlite"), `
		create table fileinfo (file text, page int, position_y float, time timestamp);
		insert into fileinfo values ('/lib/pdf/a.pdf', 3, 0.4, '2026-12-01 06:55:51'),
			('/lib/pdf/b.pdf', 0, 0.01, '2026-11-01 10:00:00'), ('/elsewhere.pdf', 1, 0.5, '2026-12-01 00:00:00');`)
	db(t, filepath.Join(home, "sioyek/shared.db"), `
		create table opened_books (path text, offset_y real, last_access_time text);
		create table highlights (document_path text, desc text, text_annot text, begin_y real);
		insert into opened_books values ('hb', 7900, '2026-11-20 10:00:00'), ('ha', 100, '2026-01-01 00:00:00');
		insert into highlights values ('hb', 'a key
			line', 'why', 1700), ('hb', 'first', '', 10), ('hz', 'not ours', '', 1);`)
	sizes["ha"] = [2]float64{10, 800}
	sizes["hb"] = [2]float64{10, 800}
	ps := []*lib.Paper{{Name: "a", PDF: "/lib/pdf/a.pdf", Hash: "ha"}, {Name: "b", PDF: "/lib/pdf/b.pdf", Hash: "hb"}}
	d, errs := Read(home, ps)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	want := map[string]Place{
		"a": {Page: 4, Pages: 10, At: 0.4, Time: time.Date(2026, 12, 1, 6, 55, 51, 0, time.UTC), Viewer: "zathura"},
		"b": {Page: 10, Pages: 10, At: 7900.0 / 8000, Time: time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC), Viewer: "sioyek"},
	}
	if !reflect.DeepEqual(d.Places, want) {
		t.Errorf("places\n got %+v\nwant %+v", d.Places, want)
	}
	if !d.Places["b"].End() || d.Places["a"].End() {
		t.Error("End")
	}
	hs := []Highlight{{Text: "first", Page: 1}, {Text: "a key line", Note: "why", Page: 3}}
	if !reflect.DeepEqual(d.Highlights, map[string][]Highlight{"b": hs}) {
		t.Errorf("highlights %+v", d.Highlights)
	}
	if d, errs := Read(t.TempDir(), ps); len(errs) > 0 || len(d.Places) > 0 {
		t.Errorf("no viewers: %v %v", d, errs)
	}
}
