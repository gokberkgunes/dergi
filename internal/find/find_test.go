package find

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestWalk(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{"a/x.pdf", "a/b/Y.PDF", "a/.hidden/z.pdf", ".dot.pdf", "c/notes.txt", "skip/w.pdf", "d.pdf"} {
		p := filepath.Join(root, f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o644)
	}
	os.Symlink(filepath.Join(root, "a"), filepath.Join(root, "link"))
	files := Walk([]string{root, filepath.Join(root, "a")}, func(p string) bool { return strings.HasSuffix(p, "/skip") })
	var got []string
	for _, f := range files {
		got = append(got, strings.TrimPrefix(f.Path, root+"/"))
	}
	if !reflect.DeepEqual(got, []string{"a/b/Y.PDF", "a/x.pdf", "d.pdf"}) {
		t.Errorf("got %q", got)
	}
}

func TestLikely(t *testing.T) {
	for _, c := range []struct {
		pages int
		text  string
		want  bool
	}{
		{12, "J. Fluid Mech. doi:10.1017/jfm.2023.156", true},
		{12, "Abstract. We study flows.", true},
		{12, "Homework 3: velocity 10.5 m/s", false},
		{2, "Abstract", false},
		{300, "doi 10.1/x", false},
	} {
		if got := Likely(c.pages, c.text); got != c.want {
			t.Errorf("%d %q: got %v", c.pages, c.text, got)
		}
	}
}

func TestCache(t *testing.T) {
	p := filepath.Join(t.TempDir(), "find")
	files := []*File{{Path: "/a b.pdf", Size: 3, Mtime: 4, Pages: 12, Likely: true, Looked: true}, {Path: "/new.pdf"}}
	if err := SaveCache(p, files); err != nil {
		t.Fatal(err)
	}
	got := LoadCache(p)
	if len(got) != 1 || got["/a b.pdf"] != *files[0] {
		t.Errorf("got %+v", got)
	}
}
