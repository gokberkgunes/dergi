package lib

import (
	"fmt"
	"strconv"
	"strings"
)

// Status is how far you are with a paper.
type Status int

const (
	Unread Status = iota
	Reading
	Read
)

var statusNames = []string{"unread", "reading", "read"}

func (s Status) String() string { return statusNames[s] }

// Next is the status after s, round and round: unread, reading, read.
func (s Status) Next() Status { return (s + 1) % 3 }

// Tier is how much a paper matters to your work, like WoW item quality.
// The zero Tier is Common.
type Tier int

const (
	Poor Tier = iota - 1
	Common
	Uncommon
	Rare
	Epic
	Legendary
)

var tierNames = []string{"poor", "common", "uncommon", "rare", "epic", "legendary"}

func (t Tier) String() string { return tierNames[t+1] }

// Tiers is every tier, lowest first.
var Tiers = []Tier{Poor, Common, Uncommon, Rare, Epic, Legendary}

// Paper is one paper: pdf/Name.pdf, raf/Name.raf and md/Name.md.
type Paper struct {
	Name     string // file name without extension: 2012-nepf-flow
	PDF      string // path of the pdf; "" when it is gone
	Hash     string // sha256 of the pdf, to find it again after a rename
	Title    string
	Authors  string // "Heidi M. Nepf; Marco Ghisalberti"
	Year     string
	Venue    string
	DOI      string
	Arxiv    string
	Abstract string
	Tags     []string
	Status   Status
	Tier     Tier
	Rating   int // 0-5
	Lineage  bool
	Star     bool
	Added    string   // 2026-11-30
	Opened   []string // days opened, oldest first
	Finished string
	Err      error // the first bad line of the .raf

	lines []string // the .raf as read, so edits keep comments and order
}

// Fields are the .raf keys, in the order a new file gets them.
var Fields = []string{"hash", "title", "authors", "year", "venue", "doi", "arxiv",
	"tags", "status", "tier", "rating", "star", "lineage", "added", "opened", "finished", "abstract"}

// get is the .raf value of a key.
func (p *Paper) get(k string) string {
	switch k {
	case "hash":
		return p.Hash
	case "title":
		return p.Title
	case "authors":
		return p.Authors
	case "year":
		return p.Year
	case "venue":
		return p.Venue
	case "doi":
		return p.DOI
	case "arxiv":
		return p.Arxiv
	case "abstract":
		return p.Abstract
	case "tags":
		return strings.Join(p.Tags, ", ")
	case "status":
		return p.Status.String()
	case "tier":
		return p.Tier.String()
	case "rating":
		return strconv.Itoa(p.Rating)
	case "lineage":
		return strconv.FormatBool(p.Lineage)
	case "star":
		return strconv.FormatBool(p.Star)
	case "added":
		return p.Added
	case "opened":
		return strings.Join(p.Opened, " ")
	case "finished":
		return p.Finished
	}
	return ""
}

// put reads one .raf value into the paper. Unknown keys are kept in the
// file but not used.
func (p *Paper) put(k, v string) error {
	bad := fmt.Errorf("bad %s", k)
	switch k {
	case "hash":
		p.Hash = v
	case "title":
		p.Title = v
	case "authors":
		p.Authors = v
	case "year":
		p.Year = v
	case "venue":
		p.Venue = v
	case "doi":
		p.DOI = v
	case "arxiv":
		p.Arxiv = v
	case "abstract":
		p.Abstract = v
	case "tags":
		p.Tags = SplitTags(v)
	case "status":
		i := index(statusNames, v)
		if i < 0 {
			return bad
		}
		p.Status = Status(i)
	case "tier":
		i := index(tierNames, v)
		if i < 0 {
			return bad
		}
		p.Tier = Tier(i - 1)
	case "rating":
		n, err := strconv.Atoi(v)
		if v == "" {
			n, err = 0, nil
		}
		if err != nil || n < 0 || n > 5 {
			return bad
		}
		p.Rating = n
	case "star", "lineage":
		if v != "true" && v != "false" && v != "" {
			return bad
		}
		if k == "lineage" {
			p.Lineage = v == "true"
		} else {
			p.Star = v == "true"
		}
	case "added":
		p.Added = v
	case "opened":
		p.Opened = strings.Fields(v)
	case "finished":
		p.Finished = v
	}
	return nil
}

func index(ss []string, s string) int {
	for i, x := range ss {
		if x == s {
			return i
		}
	}
	return -1
}

// parse reads a .raf file. A bad line is noted in Err and skipped.
func (p *Paper) parse(data []byte) {
	p.lines = nil
	if s := strings.TrimRight(string(data), "\n"); s != "" {
		p.lines = strings.Split(s, "\n")
	}
	legacyTier, explicitLineage := false, false
	for i, l := range p.lines {
		k, v, ok := keyValue(l)
		if k == "" && !ok {
			continue // blank or comment
		}
		err := fmt.Errorf("line %d", i+1)
		if ok {
			heirloom := k == "tier" && v == "heirloom"
			if heirloom {
				v = "common"
			}
			err = p.put(k, v)
			if err == nil {
				switch k {
				case "tier":
					legacyTier = heirloom
				case "lineage":
					explicitLineage = true
				}
			}
		}
		if err != nil && p.Err == nil {
			p.Err = fmt.Errorf("bad %s.raf line %d", p.Name, i+1)
			if ok {
				p.Err = fmt.Errorf("%w: %s", p.Err, k)
			}
		}
	}
	// Normalize the retired tier in memory. The next save persists both keys.
	if legacyTier {
		if !explicitLineage {
			p.Lineage = true
		}
		p.set("tier")
		p.set("lineage")
	}
}

// keyValue splits "key = value". A blank or comment line gives "", "", false;
// a line with no = gives the line, "", false.
func keyValue(l string) (k, v string, ok bool) {
	t := strings.TrimSpace(l)
	if t == "" || t[0] == '#' {
		return "", "", false
	}
	k, v, ok = strings.Cut(t, "=")
	if !ok {
		return t, "", false
	}
	return strings.TrimSpace(k), strings.TrimSpace(v), true
}

// set writes the paper's value of k into the .raf lines: in place of the
// first k line (later ones go), or at the end.
func (p *Paper) set(k string) {
	v := strings.Join(strings.Fields(p.get(k)), " ") // one line
	line := k + " = " + v
	if v == "" {
		line = k + " ="
	}
	var out []string
	done := false
	for _, l := range p.lines {
		if lk, _, ok := keyValue(l); ok && lk == k {
			if !done {
				out = append(out, line)
				done = true
			}
			continue
		}
		out = append(out, l)
	}
	if !done {
		out = append(out, line)
	}
	p.lines = out
}

// SplitTags reads "a, b/c" into tags, without blanks or repeats.
func SplitTags(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, t := range strings.Split(s, ",") {
		t = strings.Trim(strings.TrimSpace(t), "/")
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

// HasTag reports whether the paper has tag or one under it:
// flow matches flow and flow/vegetation.
func (p *Paper) HasTag(tag string) bool {
	for _, t := range p.Tags {
		if t == tag || strings.HasPrefix(t, tag+"/") {
			return true
		}
	}
	return false
}

// LastOpened is the last day the paper was opened, or "".
func (p *Paper) LastOpened() string {
	if len(p.Opened) == 0 {
		return ""
	}
	return p.Opened[len(p.Opened)-1]
}

// LogOpen notes that the paper was opened on day, once per day.
func (p *Paper) LogOpen(day string) {
	if p.LastOpened() != day {
		p.Opened = append(p.Opened, day)
	}
}

// FirstAuthor is the family name of the first author: "Nepf" from
// "Heidi M. Nepf; ...", "Nepf, Heidi M.; ..." or "Nepf et al.".
func (p *Paper) FirstAuthor() string {
	a, _, _ := strings.Cut(p.Authors, ";")
	a = strings.TrimSuffix(strings.TrimSpace(a), "et al.")
	if last, _, ok := strings.Cut(a, ","); ok {
		return strings.TrimSpace(last)
	}
	f := strings.Fields(a)
	if len(f) == 0 {
		return ""
	}
	return f[len(f)-1]
}
