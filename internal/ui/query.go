package ui

import (
	"slices"
	"strconv"
	"strings"

	"raf/internal/config"
	"raf/internal/lib"
)

// qword is one word of a / query. Every word must match, in any order,
// any case:
//
//	#flow       a tag, its subtags, or any part of one (#veg: flow/vegetation)
//	@nepf       an author
//	y:2012      a year; y:201 is the 2010s; y:2010-2015 a span
//	is:reading  a status, star, a tier, or missing (no pdf)
//	r:4         rated 4 or more
//	anything else is looked for in the title, authors, year, venue, tags,
//	file name and notes
//
// A sign with nothing after it yet (#, y:) matches all, so the list does
// not go blank while you type.
type qword struct {
	kind byte // '#', '@', 'y', 'i', 'r', or 0 for a plain word
	s    string
}

var signs = []struct {
	prefix string
	kind   byte
}{{"#", '#'}, {"@", '@'}, {"y:", 'y'}, {"is:", 'i'}, {"r:", 'r'}}

func parseQuery(q string) []qword {
	var out []qword
	for _, f := range strings.Fields(strings.ToLower(q)) {
		w := qword{s: f}
		for _, s := range signs {
			if rest, ok := strings.CutPrefix(f, s.prefix); ok {
				w = qword{s.kind, rest}
				break
			}
		}
		out = append(out, w)
	}
	return out
}

// isNames are the words is: knows.
var isNames = func() []string {
	ns := []string{"star", "missing", "lineage"}
	for s := lib.Unread; s <= lib.Read; s++ {
		ns = append(ns, s.String())
	}
	for _, t := range lib.Tiers {
		ns = append(ns, t.String())
	}
	return ns
}()

// matches reports whether the paper holds every word. notes gives its
// notes, read only when a plain word is not found elsewhere.
func matches(p *lib.Paper, ws []qword, mode config.RatingSystem, notes func() string) bool {
	var hay string
	for _, w := range ws {
		if w.s == "" && w.kind != 0 {
			continue
		}
		switch w.kind {
		case '#':
			if !slices.ContainsFunc(p.Tags, func(t string) bool {
				t = strings.ToLower(t)
				return strings.HasPrefix(t, w.s) || strings.Contains(t, "/"+w.s)
			}) {
				return false
			}
		case '@':
			if !strings.Contains(strings.ToLower(p.Authors), w.s) {
				return false
			}
		case 'y':
			if !yearIn(p.Year, w.s) {
				return false
			}
		case 'i':
			if !isA(p, w.s, mode) {
				return false
			}
		case 'r':
			if !mode.Numeric() {
				return false
			}
			if n, err := strconv.Atoi(w.s); err == nil && p.Rating < n {
				return false
			}
		default:
			if hay == "" {
				hay = strings.ToLower(strings.Join([]string{p.Title, p.Authors, p.Year, p.Venue,
					strings.Join(p.Tags, " "), p.Name}, " "))
			}
			if !strings.Contains(hay, w.s) && (notes == nil || !strings.Contains(strings.ToLower(notes()), w.s)) {
				return false
			}
		}
	}
	return true
}

// yearIn reports whether year fits y:2012, y:201 (a start), y:2010-2015,
// y:2010- or y:-2000. Ends are compared as far as they are typed.
func yearIn(year, s string) bool {
	lo, hi, span := strings.Cut(s, "-")
	if !span {
		return strings.HasPrefix(year, lo)
	}
	cut := func(b string) string { return year[:min(len(year), len(b))] }
	return year != "" && (lo == "" || cut(lo) >= lo) && (hi == "" || cut(hi) <= hi)
}

// isA reports whether the paper is what is:s says. A whole name is
// exact (is:read is not reading); a part matches every name it starts.
func isA(p *lib.Paper, s string, mode config.RatingSystem) bool {
	names := []string{p.Status.String()}
	if !mode.Numeric() {
		names = append(names, p.Tier.String())
	}
	if p.Lineage {
		names = append(names, "lineage")
	}
	if p.Star {
		names = append(names, "star")
	}
	if p.PDF == "" {
		names = append(names, "missing")
	}
	whole := slices.Contains(isNames, s)
	return slices.ContainsFunc(names, func(n string) bool { return n == s || !whole && strings.HasPrefix(n, s) })
}
