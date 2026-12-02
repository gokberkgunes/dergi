// Package config reads the small config file: key = value lines, then
// [inbox], [find] and [ignore] sections with one path per line.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// RatingSystem selects how papers are rated and displayed.
type RatingSystem string

const (
	Tier  RatingSystem = "tier"
	Stars RatingSystem = "stars"
	Grade RatingSystem = "grade"
)

func (r RatingSystem) Numeric() bool { return r == Stars || r == Grade }

// Config holds all settings.
type Config struct {
	Hints        bool // key hints on the bottom line
	Effects      bool // card-game effects; false keeps everything still
	RatingSystem RatingSystem
	Theme        string   // terminal or table
	Sort         string   // how lists sort: opened, added, year, title, rating, tier
	Clipboard    string   // auto, wayland or x11
	Library      string   // where pdf/, raf/ and md/ live; may start with ~/
	Opener       string   // auto, or a command that gets the pdf path last
	AddMode      string   // auto, move, copy or ask
	StreakFire   int      // days in a row before the streak burns
	Inbox        []string // folders where new papers land
	Find         []string // folders Find looks through
	Ignore       []string // files and folders the inbox and Find leave out
}

// Default settings.
func Default() Config {
	return Config{RatingSystem: Tier, Hints: true, Effects: true, Theme: "terminal", Sort: "opened", Clipboard: "auto", Library: "~/.local/share/raf", Opener: "auto",
		AddMode: "auto", StreakFire: 7, Inbox: []string{"$XDG_DOWNLOAD_DIR", "/tmp"}, Find: []string{"~", "/tmp"}}
}

// sections are the [name] parts of the file, each a list of paths.
var sections = map[string]func(c *Config) *[]string{
	"[inbox]":  func(c *Config) *[]string { return &c.Inbox },
	"[find]":   func(c *Config) *[]string { return &c.Find },
	"[ignore]": func(c *Config) *[]string { return &c.Ignore },
}

// Load reads the config file. A missing file means defaults.
func Load(path string) (Config, error) {
	c := Default()
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	n := 0
	var list *[]string // the section being read
	bad := func(what string) error { return fmt.Errorf("bad config line %d: %s", n, what) }
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		switch {
		case line == "" || strings.HasPrefix(line, "#"):
			continue
		case sections[line] != nil:
			list = sections[line](&c)
			*list = nil // the file's list, not the default one
			continue
		case strings.HasPrefix(line, "["):
			return c, bad(line)
		case list != nil:
			p, ok := value(line)
			if !ok {
				return c, bad(line)
			}
			*list = append(*list, p)
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return c, bad(line)
		}
		k = strings.TrimSpace(k)
		v, ok = value(v)
		if !ok {
			return c, bad(k)
		}
		switch k {
		case "hints", "effects":
			if v != "true" && v != "false" {
				return c, bad(k)
			}
			*map[string]*bool{"hints": &c.Hints, "effects": &c.Effects}[k] = v == "true"
		case "rating_system":
			mode := RatingSystem(v)
			if mode != Tier && !mode.Numeric() {
				return c, bad(k)
			}
			c.RatingSystem = mode
		case "sort":
			if !slices.Contains([]string{"opened", "added", "year", "title", "rating", "tier"}, v) {
				return c, bad(k)
			}
			c.Sort = v
		case "clipboard":
			if v != "auto" && v != "wayland" && v != "x11" {
				return c, bad(k)
			}
			c.Clipboard = v
		case "theme":
			if v != "terminal" && v != "table" {
				return c, bad(k)
			}
			c.Theme = v
		case "library":
			if v == "" {
				return c, bad(k)
			}
			c.Library = v
		case "opener":
			if v == "" {
				return c, bad(k)
			}
			c.Opener = v
		case "streak_fire":
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return c, bad(k)
			}
			c.StreakFire = n
		case "add_mode":
			if v != "auto" && v != "move" && v != "copy" && v != "ask" {
				return c, bad(k)
			}
			c.AddMode = v
		default:
			return c, bad(k)
		}
	}
	return c, sc.Err()
}

// value reads one value: "quoted", 'quoted' or bare.
func value(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" || (s[0] != '"' && s[0] != '\'') {
		return s, true
	}
	if len(s) < 2 || s[len(s)-1] != s[0] {
		return "", false
	}
	return s[1 : len(s)-1], true
}

// SetIgnore adds a path to the [ignore] section, which is always last.
// A missing file is made.
func SetIgnore(path, p string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return err
	}
	var out []string
	if s := strings.TrimRight(string(data), "\n"); s != "" {
		out = strings.Split(s, "\n")
	}
	in := false
	for _, l := range out {
		in = in || strings.TrimSpace(l) == "[ignore]"
	}
	if !in {
		out = append(out, "", "[ignore]")
	}
	out = append(out, p)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(strings.Join(out, "\n")+"\n"), 0o600)
}
