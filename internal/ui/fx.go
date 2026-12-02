package ui

import (
	"hash/fnv"
	"math"
	"time"
	"unicode/utf8"

	"raf/internal/lib"
	"raf/internal/term"
)

// tierColors are WoW's item quality colors. Common is the terminal's
// own text color, so it reads on light themes too.
var tierColors = map[lib.Tier]term.Color{
	lib.Poor:      term.Hex("#9d9d9d"),
	lib.Common:    0,
	lib.Uncommon:  term.Hex("#1eff00"),
	lib.Rare:      term.Hex("#0070dd"),
	lib.Epic:      term.Hex("#a335ee"),
	lib.Legendary: term.Hex("#ff8000"),
	lib.Heirloom:  term.Hex("#00ccff"),
}

// The warm card-table palette: tag chips, stars, marks.
var (
	cGold   = term.Hex("#f3b958")
	cTeal   = term.Hex("#4bc292")
	cInk    = term.Hex("#1d2326") // dark text on chips
	chipBGs = []term.Color{
		term.Hex("#fe5f55"), // red
		term.Hex("#009dff"), // blue
		cGold,
		cTeal,
		term.Hex("#8867a5"), // purple
		term.Hex("#fda200"), // orange
		term.Hex("#13afce"), // cyan
		term.Hex("#e46d9f"), // pink
	}
)

// chipColor gives each tag a steady color from the palette. Subtags take
// their top tag's color, so a tree reads as one family.
func chipColor(tag string) term.Color {
	top := tag
	for i, r := range tag {
		if r == '/' {
			top = tag[:i]
			break
		}
	}
	h := fnv.New32a()
	h.Write([]byte(top))
	return chipBGs[h.Sum32()%uint32(len(chipBGs))]
}

// tick is how often a moving effect is drawn: 20 times a second.
const tick = time.Second / 20

// wake asks for a draw again within d, for an effect that changes then.
func (a *App) wake(d time.Duration) {
	if a.next == 0 || d < a.next {
		a.next = d
	}
}

// juice is what is going on for a moment: rows flashing (a paper just
// read), titles bursting (a tier just raised) and the bottom line's pop,
// each with the clock time it started.
type juice struct {
	flash    map[string]float64
	burst    map[string]float64
	shine    map[string]float64 // a foil sweep right now: the paper was just starred
	pop      float64            // when a.msg was popped; 0 for a plain message
	popColor term.Color         // the pop's chip color
}

// How fast the effects go, all in one place to tune by eye. Times are in
// seconds, speeds in letters a second.
const (
	flashFor   = 1.2 // a read paper's row glows gold, then fades
	popFor     = 2.5 // the bottom line's pop: a chip, then colored text
	popChip    = 0.6 // of which the chip
	waveSpeed  = 25  // a burst's white wave runs through the title
	waveMost   = 2.0 // the wave takes at most this long, on long titles
	settleFor  = 1.6 // then each letter settles into its new tier color
	burstFor   = waveMost + settleFor
	foilSpeed  = 18  // the foil's band of light, once when starred
	foilBand   = 7   // half the band's width, in letters
	sparkEvery = 2.0 // a burst's sparks: how often each letter may spark
	fireFor    = 2.0 // the streak burns this long when Stats opens, then stands still
)

// begin notes an effect starting now for papers.
func (a *App) begin(m *map[string]float64, ps []*lib.Paper) {
	if *m == nil {
		*m = map[string]float64{}
	}
	for _, p := range ps {
		(*m)[p.Name] = a.now
	}
}

// popUp pops the bottom line's message in a chip of color c.
func (a *App) popUp(c term.Color) { a.juice.pop, a.juice.popColor = a.now, c }

// cheer celebrates a paper read: its row flashes and +1 pops.
func (a *App) cheer(ps []*lib.Paper) {
	a.begin(&a.juice.flash, ps)
	week := 0
	monday := mondayOf(time.Now())
	for _, p := range a.papers {
		if p.Status == lib.Read && p.Finished >= monday {
			week++
		}
	}
	a.say("+%d read · %d this week", len(ps), week)
	a.popUp(cGold)
}

// burst makes papers' titles burst into their new tier color, and pops
// the tier on the bottom line in that color.
func (a *App) burst(ps []*lib.Paper) {
	a.begin(&a.juice.burst, ps)
	t := ps[0].Tier
	a.say("%s▲ %s", count(ps), t)
	a.popUp(solid(tierColors[t]))
}

// since is how long ago an effect started, and whether it still runs.
// An ended one is forgotten.
func (a *App) since(m map[string]float64, name string, dur float64) (float64, bool) {
	t, ok := m[name]
	if !ok {
		return 0, false
	}
	if dt := a.now - t; dt < dur {
		a.wake(tick)
		return dt, true
	}
	delete(m, name)
	return 0, false
}

func (a *App) paperColor(p *lib.Paper) term.Color {
	if a.cfg.RatingSystem.Numeric() {
		return tierColors[lib.Common]
	}
	return tierColors[p.Tier]
}

// title draws text from a paper's title, like an item name in WoW: in
// its tier color, with a foil sweep when just starred and a burst when
// its tier just went up. Nothing moves unless a key started it. off is
// where text starts in the whole title, so effects flow on over wrapped
// lines.
func (a *App) title(p *lib.Paper, text string, st term.Style, off int) term.Line {
	base := a.paperColor(p)
	st.FG = base
	if !a.fx {
		return term.Line{{Text: text, St: st}}
	}
	burstAt, bursting := a.since(a.juice.burst, p.Name, burstFor)
	bursting = bursting && !a.cfg.RatingSystem.Numeric()
	sweep, sweeping := a.foil(p, utf8.RuneCountInString(p.Title))
	if !bursting && !sweeping {
		return term.Line{{Text: text, St: st}}
	}
	seed := seedOf(p.Name)
	var l term.Line
	i := off
	for _, r := range text {
		c := st
		if bursting {
			// A white wave runs left to right, then each letter settles
			// slowly into the new tier color while sparks flicker on.
			k := (burstAt - min(float64(i)/waveSpeed, waveMost)) / settleFor
			c.FG, c.Bold = blend(rgbOf(base), white, 1-clamp(k)), true
			if k > 0 && k < 1.1 && twinkle(seed+uint32(burstAt*4), i, burstAt*3/sparkEvery) {
				c.FG = blend(white, foilColor, 0.3)
			}
		}
		if sweeping { // a band of light behind the letters, brightest in its middle
			if d := math.Abs(float64(i) - sweep); d < foilBand {
				k := 1 - d/foilBand
				c.BG = blend(foilDark, foilLight, k*k)
				c.FG, c.Bold = blend(rgbOf(c.FG), white, k), true
			}
		}
		l = append(l, term.Seg{Text: string(r), St: c})
		i++
	}
	return compact(l)
}

// foil is where the light band is on a title of n letters just starred,
// while it sweeps, once. The band runs at foilSpeed, so a long title
// takes longer, and a list row sees it as long as a short one does.
func (a *App) foil(p *lib.Paper, n int) (at float64, now bool) {
	if !p.Star {
		return 0, false
	}
	dt, ok := a.since(a.juice.shine, p.Name, float64(n+2*foilBand)/foilSpeed)
	if !ok {
		return 0, false
	}
	return dt*foilSpeed - foilBand, true
}

var (
	white     = [3]float64{0xff, 0xff, 0xff}
	foilColor = [3]float64{0xdf, 0xec, 0xff} // silver-blue
	foilDark  = [3]float64{0x24, 0x2e, 0x44} // the band's edges: steel in the dark
	foilLight = [3]float64{0x8f, 0xa8, 0xd8} // its middle: light on steel
)

// twinkle reports whether letter i glints at t: each letter for a
// quarter second out of every three, at its own time.
func twinkle(seed uint32, i int, t float64) bool {
	h := (seed ^ uint32(i)*2654435761) >> 16
	return math.Mod(t/3+float64(h%1000)/1000, 1) < 0.08
}

func seedOf(s string) uint32 {
	h := fnv.New32a()
	h.Write([]byte(s))
	return h.Sum32()
}

// compact joins neighbor segments of one style.
func compact(l term.Line) term.Line {
	var out term.Line
	for _, s := range l {
		if n := len(out); n > 0 && out[n-1].St == s.St {
			out[n-1].Text += s.Text
			continue
		}
		out = append(out, s)
	}
	return out
}

// rgbOf is a color's red, green and blue. The theme's text color stands
// in for none; the terminal's own colors count as light grey, or dark
// grey for the selection.
func rgbOf(c term.Color) [3]float64 {
	if c == 0 && cur.text != 0 {
		c = cur.text
	}
	if r, g, b, ok := c.Parts(); ok {
		return [3]float64{float64(r), float64(g), float64(b)}
	}
	if c == term.Idx(238) {
		return [3]float64{0x44, 0x44, 0x44}
	}
	return [3]float64{0xc8, 0xc8, 0xc8}
}

// solid is c as a 24-bit color: the terminal's own text color as light
// grey, so it can be a chip's background.
func solid(c term.Color) term.Color { return blend(rgbOf(c), rgbOf(c), 0) }

// blend is c moved toward d by k (0 to 1).
func blend(c, d [3]float64, k float64) term.Color {
	k = clamp(k)
	u := func(i int) uint8 { return uint8(math.Round(c[i] + (d[i]-c[i])*k)) }
	return term.RGB(u(0), u(1), u(2))
}

func clamp(k float64) float64 { return math.Max(0, math.Min(1, k)) }

// mondayOf is the Monday of t's week, as a day.
func mondayOf(t time.Time) string {
	return t.AddDate(0, 0, -(int(t.Weekday())+6)%7).Format("2006-01-02")
}
