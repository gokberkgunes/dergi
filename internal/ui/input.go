package ui

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"raf/internal/term"
)

// inputView asks for one line of text. With words, it completes the word
// being typed (after the last comma) on tab and lists what matches.
type inputView struct {
	label string
	text  []rune
	done  func(string)
	words func() []string // what tab completes from; nil for none
}

func (v *inputView) Typing() bool { return true }

// word is the word being typed: after the last comma and a leading -.
// start is where it begins in text.
func (v *inputView) word() (w string, start int) {
	s := string(v.text)
	i := strings.LastIndex(s, ",") + 1
	for i < len(s) && (s[i] == ' ' || s[i] == '-') {
		i++
	}
	return s[i:], utf8.RuneCountInString(s[:i])
}

// matches are the words that start with what is being typed.
func (v *inputView) matches() []string {
	if v.words == nil {
		return nil
	}
	w, _ := v.word()
	lw := strings.ToLower(w)
	var out []string
	for _, c := range v.words() {
		if strings.HasPrefix(strings.ToLower(c), lw) && c != w {
			out = append(out, c)
		}
	}
	return out
}

func (v *inputView) Draw(a *App, w, h int) []term.Line {
	lines := []term.Line{{
		{Text: " " + v.label + ": ", St: sBold}, {Text: string(v.text)}, {Text: "_", St: sDim},
	}}
	if ms := v.matches(); len(ms) > 0 {
		lines = append(lines, nil)
		for _, m := range ms {
			lines = append(lines, term.Line{{Text: "   "}, {Text: m, St: term.Style{FG: chipColor(m)}}})
		}
	}
	return frame(w, h, w-2, term.Line{{Text: "raf", St: sBold}}, lines, nil)
}

func (v *inputView) Hints(a *App) []string {
	if v.words != nil {
		return []string{"enter: ok", "tab: complete", "esc: cancel"}
	}
	return []string{"enter: ok", "esc: cancel"}
}

func (v *inputView) Key(a *App, k string) {
	switch {
	case k == "enter":
		v.done(string(v.text))
	case k == "esc":
		a.pop()
	case k == "backspace":
		if len(v.text) > 0 {
			v.text = v.text[:len(v.text)-1]
		}
	case k == "ctrl-u":
		v.text = nil
	case k == "ctrl-w":
		t := strings.TrimRight(string(v.text), " ,")
		i := strings.LastIndexAny(t, " ,")
		v.text = []rune(t[:i+1])
	case k == "tab":
		v.complete()
	case utf8.RuneCountInString(k) == 1:
		v.text = append(v.text, []rune(k)...)
	}
}

// complete fills in what all matches share. One match is filled in whole,
// with a comma after it, ready for the next tag. A word that is already
// whole and goes no further just gets the comma.
func (v *inputView) complete() {
	ms := v.matches()
	if len(ms) == 0 {
		if w, _ := v.word(); w != "" && v.words != nil && slices.Contains(v.words(), w) {
			v.text = append(v.text, []rune(", ")...)
		}
		return
	}
	common := []rune(ms[0])
	for _, m := range ms[1:] {
		mr := []rune(m)
		n := 0
		for n < len(common) && n < len(mr) && unicode.ToLower(common[n]) == unicode.ToLower(mr[n]) {
			n++
		}
		common = common[:n]
	}
	w, start := v.word()
	if len(common) < utf8.RuneCountInString(w) {
		return
	}
	if len(ms) == 1 {
		common = append(common, []rune(", ")...)
	}
	v.text = append(v.text[:start:start], common...)
}
