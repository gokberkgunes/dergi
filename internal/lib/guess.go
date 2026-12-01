package lib

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	yearRe = regexp.MustCompile(`(?:^|[^0-9])((?:19|20)[0-9]{2})(?:[^0-9]|$)`)
	rafRe  = regexp.MustCompile(`^([a-z]+)((?:19|20)[0-9]{2})-(.+)$`)
)

// Guess reads a title, authors and year from a file name. It knows raf's
// own names (nepf2012-flow-and-transport) and Zotero's
// (Nepf - 2012 - Flow and Transport); anything else becomes the title.
func Guess(name string) (title, authors, year string) {
	if parts := strings.Split(name, " - "); len(parts) >= 3 && isYear(parts[1]) {
		return strings.Join(parts[2:], " - "), strings.ReplaceAll(parts[0], " and ", "; "), parts[1]
	}
	if m := rafRe.FindStringSubmatch(name); m != nil {
		return upFirst(strings.ReplaceAll(m[3], "-", " ")), upFirst(m[1]), m[2]
	}
	if m := yearRe.FindStringSubmatch(name); m != nil {
		year = m[1]
	}
	title = strings.Join(strings.Fields(strings.NewReplacer("_", " ", "-", " ").Replace(name)), " ")
	return title, "", year
}

func isYear(s string) bool {
	return len(s) == 4 && (strings.HasPrefix(s, "19") || strings.HasPrefix(s, "20")) &&
		strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' }) < 0
}

func upFirst(s string) string {
	if s == "" {
		return s
	}
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}
