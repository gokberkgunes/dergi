package ui

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"raf/internal/config"
	"raf/internal/lib"
	"raf/internal/term"
)

// stats are the numbers of the Stats page.
type stats struct {
	streak                        int            // days in a row with a paper opened, to today
	readWeek, readMonth, readYear int            // papers finished since Monday, the 1st, New Year
	opens                         map[string]int // papers opened each day
	status                        [3]int
	ratings                       [6]int
	tiers                         map[lib.Tier]int
	tags                          []tagCount // top tags, most papers first
}

type tagCount struct {
	tag string
	n   int
}

func makeStats(ps []*lib.Paper, now time.Time) stats {
	s := stats{opens: map[string]int{}, tiers: map[lib.Tier]int{}}
	day := func(t time.Time) string { return t.Format("2006-01-02") }
	monday, first, newYear := mondayOf(now), day(now)[:8]+"01", day(now)[:5]+"01-01"
	tags := map[string]int{}
	for _, p := range ps {
		for _, d := range p.Opened {
			s.opens[d]++
		}
		s.status[p.Status]++
		s.tiers[p.Tier]++
		s.ratings[p.Rating]++
		if p.Status == lib.Read && p.Finished != "" {
			s.readWeek += b2i(p.Finished >= monday)
			s.readMonth += b2i(p.Finished >= first)
			s.readYear += b2i(p.Finished >= newYear)
		}
		seen := map[string]bool{}
		for _, t := range p.Tags {
			top, _, _ := strings.Cut(t, "/")
			if !seen[top] {
				seen[top] = true
				tags[top]++
			}
		}
	}
	d := now
	if s.opens[day(d)] == 0 {
		d = d.AddDate(0, 0, -1) // nothing yet today: the streak lives on until midnight
	}
	for s.opens[day(d)] > 0 {
		s.streak++
		d = d.AddDate(0, 0, -1)
	}
	for t, n := range tags {
		s.tags = append(s.tags, tagCount{t, n})
	}
	slices.SortFunc(s.tags, func(a, b tagCount) int { return cmp.Or(cmp.Compare(b.n, a.n), strings.Compare(a.tag, b.tag)) })
	return s
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// statsView is the Stats page. Its numbers roll up when it opens.
type statsView struct{ opened float64 }

// roll is n rolling up from 0 in the first moment of the page.
func (a *App) roll(n int, opened float64) int {
	k := (a.now - opened) / 0.8
	if k >= 1 || !a.fx {
		return n
	}
	a.wake(tick)
	return int(math.Round(float64(n) * (1 - math.Pow(1-k, 3)))) // fast, then slowing
}

// statsLines draws the stats in w cells. full adds the tiers and tags.
func (a *App) statsLines(w int, opened float64, full bool) []term.Line {
	s := makeStats(a.papers, time.Now())
	n := func(x int) string { return fmt.Sprint(a.roll(x, opened)) }
	gold := term.Style{FG: cGold, Bold: true}
	var out []term.Line

	fire := s.streak >= a.cfg.StreakFire
	streak := fmt.Sprintf(" %s days", n(s.streak))
	if s.streak == 1 {
		streak = " 1 day"
	}
	burn := fireFor // the fire burns as the page opens, then stands still
	if a.fx {
		burn = min(a.now-opened, fireFor)
	}
	if fire && a.fx {
		out = append(out, flames(len(streak)+2, burn)...)
	}
	l := term.Line{{Text: " streak  ", St: sDim}}
	if fire {
		l = append(l, fireText(streak, burn)...)
		if burn < fireFor {
			a.wake(tick)
		}
	} else {
		l = append(l, term.Seg{Text: streak, St: gold})
	}
	out = append(out, l, nil)

	out = append(out, term.Line{{Text: " read    ", St: sDim},
		{Text: " " + n(s.readWeek), St: gold}, {Text: " this week   ", St: sDim},
		{Text: n(s.readMonth), St: gold}, {Text: " this month   ", St: sDim},
		{Text: n(s.readYear), St: gold}, {Text: " this year", St: sDim}}, nil)
	out = append(out, heatmap(s.opens, w)...)
	out = append(out, nil, term.Line{{Text: " papers  ", St: sDim},
		{Text: " ○ ", St: sDim}, {Text: n(s.status[lib.Unread]) + " unread  "},
		{Text: "◆ ", St: term.Style{FG: cTeal}}, {Text: n(s.status[lib.Reading]) + " reading  "},
		{Text: "✓ ", St: term.Style{FG: cTeal}}, {Text: n(s.status[lib.Read]) + " read"}})
	if !full {
		return out
	}

	out = append(out, nil)
	most := 1
	addBar := func(group, name string, c int, st term.Style) {
		if c == 0 {
			return
		}
		label := "         "
		if out[len(out)-1] == nil {
			label = " " + pad(group, 8)
		}
		bar := max(1, c*min(max(w-30, 10), 30)/most)
		out = append(out, term.Line{{Text: label, St: sDim}, {Text: pad(name, 10), St: st},
			{Text: strings.Repeat("▰", a.roll(bar, opened)), St: st}, {Text: " " + n(c), St: sDim}})
	}
	if a.cfg.RatingSystem.Numeric() {
		most = max(1, slices.Max(s.ratings[:]))
		for score := 5; score >= 0; score-- {
			if a.cfg.RatingSystem == config.Grade {
				addBar("grades", grade(score), s.ratings[score], sBold)
			} else {
				addBar("stars", stars(score), s.ratings[score], gold)
			}
		}
	} else {
		for _, c := range s.tiers {
			most = max(most, c)
		}
		for _, t := range slices.Backward(lib.Tiers) {
			addBar("tiers", t.String(), s.tiers[t], term.Style{FG: tierColors[t]})
		}
	}
	if len(s.tags) > 0 {
		var names, keys []string
		for _, t := range s.tags[:min(len(s.tags), 12)] {
			names = append(names, fmt.Sprintf("%s %d", t.tag, t.n))
			keys = append(keys, t.tag)
		}
		for i, l := range chipsOf(names, keys, w-10) {
			label := " tags    "
			if i > 0 {
				label = "         "
			}
			if i == 0 {
				out = append(out, nil)
			}
			out = append(out, append(term.Line{{Text: label, St: sDim}}, l...))
		}
	}
	return out
}

// heatmap is the days you opened papers, the last weeks in columns,
// Monday on top: dim dots, then deeper gold the more papers.
func heatmap(opens map[string]int, w int) []term.Line {
	weeks := min(26, max((w-12)/2, 4))
	now := time.Now()
	monday, _ := time.ParseInLocation("2006-01-02", mondayOf(now), time.Local)
	start := monday.AddDate(0, 0, -7*(weeks-1))
	out := make([]term.Line, 7)
	for r, name := range []string{"Mon", "", "Wed", "", "Fri", "", "Sun"} {
		out[r] = term.Line{{Text: " " + pad(name, 8), St: sDim}}
		for c := range weeks {
			d := start.AddDate(0, 0, 7*c+r)
			if d.After(now) {
				break
			}
			cell := term.Seg{Text: "· ", St: sDim}
			if k := opens[d.Format("2006-01-02")]; k > 0 {
				cell = term.Seg{Text: "■ ", St: term.Style{FG: blend([3]float64{0x5a, 0x46, 0x20}, rgbOf(cGold), float64(min(k, 4))/4)}}
			}
			out[r] = append(out[r], cell)
		}
	}
	return out
}

// fireColors are a flame's, from its root to its tips.
var fireColors = []term.Color{term.Hex("#fe5f55"), term.Hex("#fd7b3c"), term.Hex("#fda200"), term.Hex("#f3b958")}

// fireText draws text burning: each letter in a flame color, as it
// flickers at t.
func fireText(s string, t float64) term.Line {
	var l term.Line
	i := 0
	for _, r := range s {
		f := (math.Sin(t*9+float64(i)*1.7) + math.Sin(t*13.3+float64(i)*0.6) + 2) / 4
		l = append(l, term.Seg{Text: string(r), St: term.Style{FG: fireColors[min(int(f*4), 3)], Bold: true}})
		i++
	}
	return compact(l)
}

// flames are three rows of fire over the streak, w wide, as they flicker
// at t.
func flames(w int, t float64) []term.Line {
	const blocks = " ▁▂▃▄▅▆▇█"
	rs := []rune(blocks)
	out := make([]term.Line, 3)
	for c := range w {
		// height in rows, 0 to 3: taller in the middle, flickering
		mid := 1 - math.Abs(float64(c)-float64(w-1)/2)/(float64(w)/2+1)
		f := (math.Sin(t*7+float64(c)*2.1) + math.Sin(t*11.7+float64(c)*0.9) + 2) / 4
		h := 3 * mid * (0.45 + 0.55*f)
		for r := range 3 { // r 0 is the top row
			level := h - float64(2-r)
			ch := " "
			switch {
			case level >= 1:
				ch = "█"
			case level > 0:
				ch = string(rs[int(level*8)])
			}
			out[r] = append(out[r], term.Seg{Text: ch, St: term.Style{FG: fireColors[[]int{3, 2, 0}[r]]}})
		}
	}
	for r := range out {
		out[r] = append(term.Line{{Text: "        "}}, compact(out[r])...)
	}
	return out
}

func (v *statsView) Draw(a *App, w, h int) []term.Line {
	return frame(w, h, w-2, term.Line{{Text: "stats", St: sBold}}, a.statsLines(w-2, v.opened, true), nil)
}

func (v *statsView) Hints(a *App) []string { return []string{"h: back"} }

func (v *statsView) Key(a *App, k string) {
	switch k {
	case "h", "left", "esc":
		a.pop()
	}
}

// statsItem is the start page item of Stats: the streak, and the page
// small in the preview.
func statsItem(a *App) menuItem {
	count := ""
	if s := makeStats(a.papers, time.Now()); s.streak > 0 {
		count = fmt.Sprintf("%d days", s.streak)
	}
	return menuItem{
		label: "Stats",
		count: count,
		do:    func(a *App) { a.push(&statsView{opened: a.now}) },
		prev: func(a *App, w, rows int) []term.Line {
			return a.statsLines(w, math.Inf(-1), false) // opened long ago: no roll, no burn
		},
	}
}
