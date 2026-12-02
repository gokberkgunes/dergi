package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func write(t *testing.T, s string) string {
	p := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMissingIsDefault(t *testing.T) {
	c, err := Load(filepath.Join(t.TempDir(), "nope"))
	if err != nil || !reflect.DeepEqual(c, Default()) {
		t.Fatalf("got %+v, %v", c, err)
	}
}

func TestShippedConfigIsDefault(t *testing.T) {
	c, err := Load("../../doc/config")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c, Default()) {
		t.Errorf("doc/config = %+v, code default = %+v", c, Default())
	}
}

func TestLoad(t *testing.T) {
	c, err := Load(write(t, "# hi\nhints = false\neffects=false\nlibrary = \"~/my papers\"\nopener = zathura --fork\n"+
		"add_mode = copy\n\n[inbox]\n# mine\n~/dl\n\n[ignore]\n\"/tmp/a b.pdf\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := Config{RatingSystem: Tier, Hints: false, Effects: false, Theme: "terminal", Sort: "opened", Clipboard: "auto", Library: "~/my papers", Opener: "zathura --fork", AddMode: "copy", StreakFire: 7,
		Inbox: []string{"~/dl"}, Find: []string{"~", "/tmp"}, Ignore: []string{"/tmp/a b.pdf"}}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("got %+v, want %+v", c, want)
	}
}

func TestBad(t *testing.T) {
	for in, want := range map[string]string{
		"hints = yes":          "bad config line 1: hints",
		"\nnope = 1":           "bad config line 2: nope",
		"just words":           "bad config line 1: just words",
		"library =":            "bad config line 1: library",
		"opener = \"open":      "bad config line 1: opener",
		"[found]":              "bad config line 1: [found]",
		"add_mode = mv":        "bad config line 1: add_mode",
		"streak_fire = 0":      "bad config line 1: streak_fire",
		"theme = dark":         "bad config line 1: theme",
		"rating_system = both": "bad config line 1: rating_system",
		"sort = size":          "bad config line 1: sort",
		"clipboard = mac":      "bad config line 1: clipboard",
		"[inbox]\n\"/x":        "bad config line 2: \"/x",
	} {
		_, err := Load(write(t, in))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %s", in, err, want)
		}
	}
}

func TestSetIgnore(t *testing.T) {
	p := write(t, "hints = true\n")
	if err := SetIgnore(p, "/tmp/x.pdf"); err != nil {
		t.Fatal(err)
	}
	if err := SetIgnore(p, "~/old/"); err != nil {
		t.Fatal(err)
	}
	c, err := Load(p)
	if err != nil || !reflect.DeepEqual(c.Ignore, []string{"/tmp/x.pdf", "~/old/"}) || !c.Hints {
		t.Errorf("got %+v, %v", c, err)
	}
}
