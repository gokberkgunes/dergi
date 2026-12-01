package term

import (
	"bufio"
	"bytes"
	"strings"
	"testing"
)

func TestWidth(t *testing.T) {
	for s, w := range map[string]int{
		"abc":         3,
		"çağ":         3,
		"é":          1, // e + combining acute
		"日本":          4,
		"◆★○✓▰":       5,
		"a\tb":        6,
		"x​y":         2,
		"🎉":           2,
		"":            0,
		"Flow · 2012": 11,
	} {
		if got := Width(s); got != w {
			t.Errorf("Width(%q) = %d, want %d", s, got, w)
		}
	}
}

func TestCut(t *testing.T) {
	for _, c := range []struct {
		s    string
		w    int
		want string
	}{
		{"abcdef", 3, "abc"},
		{"日本語", 3, "日"},
		{"日本語", 4, "日本"},
		{"ab", 5, "ab"},
	} {
		if got := Cut(c.s, c.w); got != c.want {
			t.Errorf("Cut(%q, %d) = %q, want %q", c.s, c.w, got, c.want)
		}
	}
}

func TestHex(t *testing.T) {
	r, g, b, ok := Hex("#ff8000").Parts()
	if !ok || r != 0xff || g != 0x80 || b != 0 {
		t.Errorf("Hex parts = %d %d %d %v", r, g, b, ok)
	}
	if Hex("nope") != 0 {
		t.Error("bad hex should be the default color")
	}
}

func TestSGR(t *testing.T) {
	for _, c := range []struct {
		st   Style
		want string
	}{
		{Plain, "\x1b[0m"},
		{Style{FG: Idx(2), Bold: true}, "\x1b[0;1;32m"},
		{Style{FG: Idx(9)}, "\x1b[0;91m"},
		{Style{BG: Idx(238)}, "\x1b[0;48;5;238m"},
		{Style{FG: RGB(1, 2, 3)}, "\x1b[0;38;2;1;2;3m"},
	} {
		if got := sgr(c.st, 0); got != c.want {
			t.Errorf("sgr(%+v) = %q, want %q", c.st, got, c.want)
		}
	}
}

// draw runs Draw on a fake terminal and returns what it wrote.
func draw(t *Term, lines []Line) string {
	var buf bytes.Buffer
	t.out = bufio.NewWriter(&buf)
	t.Draw(lines, 0)
	return buf.String()
}

func TestDrawDiff(t *testing.T) {
	tm := &Term{W: 10, H: 2}
	first := draw(tm, []Line{Text("hello", Plain), Text("world", Plain)})
	if !strings.Contains(first, "\x1b[2J") || !strings.Contains(first, "hello") {
		t.Fatalf("first draw should paint everything: %q", first)
	}
	if again := draw(tm, []Line{Text("hello", Plain), Text("world", Plain)}); strings.ContainsAny(again, "hw") {
		t.Errorf("same screen should write nothing: %q", again)
	}
	diff := draw(tm, []Line{Text("hello", Plain), Text("wOrld", Plain)})
	if !strings.Contains(diff, "\x1b[2;2H") || !strings.Contains(diff, "O") || strings.Contains(diff, "hello") {
		t.Errorf("only the changed cell should be written: %q", diff)
	}
	wide := draw(tm, []Line{Text("日本", Plain), Text("wOrld", Plain)})
	if !strings.Contains(wide, "日本") {
		t.Errorf("wide chars: %q", wide)
	}
}

func TestParseAnswers(t *testing.T) {
	got := parse([]byte("\x1b[?62;4;22c\x1b[6;20;10tx"))
	want := []string{"da:62;4;22", "cell:20;10", "x"}
	if len(got) != len(want) {
		t.Fatalf("got %q", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got %q", got)
		}
	}
}
