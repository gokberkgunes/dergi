package lib

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// FileName is the name a paper's files get: the first author's family
// name and the year, then the first five title words, in lowercase ascii
// with dashes: ghisalberti2002-mixing-layers-and-coherent-structures.
func FileName(p *Paper) string {
	head := strings.Join(words(p.FirstAuthor()), "")
	if isYear(p.Year) {
		head += p.Year
	}
	parts := words(p.Title)
	if len(parts) > 5 {
		parts = parts[:5]
	}
	if head != "" {
		parts = append([]string{head}, parts...)
	}
	if len(parts) == 0 {
		return "paper"
	}
	return strings.Join(parts, "-")
}

// words splits s into lowercase ascii words. Accents come off (Rowiński:
// rowinski), apostrophes go (O'Connor: oconnor), other letters are dropped.
func words(s string) []string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r == '\'' || r == '’':
		case r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			b.WriteRune(r)
		case fold[r] != "":
			b.WriteString(fold[r])
		default:
			b.WriteByte(' ')
		}
	}
	return strings.Fields(b.String())
}

// fold is the plain letter of each accented one.
var fold = map[rune]string{'ß': "ss", 'æ': "ae", 'œ': "oe", 'þ': "th"}

func init() {
	for _, s := range []string{"aàáâãäåāăą", "cçćĉċč", "dďđð", "eèéêëēĕėęě", "gĝğġģ",
		"hĥħ", "iìíîïĩīĭįı", "jĵ", "kķ", "lĺļľŀł", "nñńņňŉ", "oòóôõöøōŏő", "rŕŗř",
		"sśŝşšș", "tţťŧț", "uùúûüũūŭůűų", "wŵ", "yýÿŷ", "zźżž"} {
		rs := []rune(s)
		for _, r := range rs[1:] {
			fold[r] = string(rs[0])
		}
	}
}

// FreeName is base, or base-2, base-3... if a paper already has it.
func (l *Library) FreeName(base string) string {
	name := base
	for i := 2; l.taken(name); i++ {
		name = fmt.Sprintf("%s-%d", base, i)
	}
	return name
}

func (l *Library) taken(name string) bool {
	for _, p := range []string{filepath.Join(l.PDFDir(), name+".pdf"), l.RafPath(name), l.NotesPath(name)} {
		if _, err := os.Lstat(p); err == nil {
			return true
		}
	}
	return false
}

// Add puts a new paper in the library under a free name made from its
// data: the pdf at src is copied or moved in ("" for none), then the
// .raf is written.
func (l *Library) Add(p *Paper, src string, move bool) error {
	p.Name = l.FreeName(FileName(p))
	if p.Added == "" {
		p.Added = Today()
	}
	if src != "" {
		if err := l.bring(p, src, move); err != nil {
			return err
		}
	}
	p.lines = nil
	return l.Save(p)
}

// Attach gives a paper with no pdf the pdf at src.
func (l *Library) Attach(p *Paper, src string, move bool) error {
	if p.PDF != "" {
		return fmt.Errorf("%s has a PDF", p.Name)
	}
	if err := l.bring(p, src, move); err != nil {
		return err
	}
	return l.Save(p, "hash")
}

// bring copies or moves the pdf at src to the paper's place.
func (l *Library) bring(p *Paper, src string, move bool) error {
	dst := filepath.Join(l.PDFDir(), p.Name+".pdf")
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("pdf/%s.pdf exists", p.Name)
	}
	h, err := copyFile(src, dst)
	if err != nil {
		return err
	}
	if move {
		if err := os.Remove(src); err != nil {
			os.Remove(dst)
			return err
		}
	}
	p.Hash, p.PDF = h, dst
	return nil
}

// TitleKey is a title made plain for matching: lowercase letters and
// digits only.
func TitleKey(title string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, strings.ToLower(title))
}

// Rename gives a paper a new name: its pdf, .raf and notes move along.
func (l *Library) Rename(p *Paper, to string) error {
	if to == p.Name {
		return nil
	}
	if l.taken(to) {
		return fmt.Errorf("%s is taken", to)
	}
	if p.PDF != "" {
		dst := filepath.Join(l.PDFDir(), to+".pdf")
		if err := os.Rename(p.PDF, dst); err != nil {
			return err
		}
		p.PDF = dst
	}
	if err := l.rename(p.Name, to); err != nil {
		return err
	}
	p.Name = to
	return nil
}

// Load reads one paper's .raf.
func (l *Library) Load(name string) (*Paper, error) {
	data, err := os.ReadFile(l.RafPath(name))
	if err != nil {
		return nil, err
	}
	p := &Paper{Name: name}
	p.parse(data)
	return p, p.Err
}

// copyFile copies a file in one step, so a crash leaves nothing half
// written, and gives its hash.
func copyFile(src, dst string) (string, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	tmp := filepath.Join(filepath.Dir(dst), "."+filepath.Base(dst)+".tmp")
	out, err := os.Create(tmp)
	if err != nil {
		return "", err
	}
	h := md5.New()
	_, err = io.Copy(io.MultiWriter(out, h), in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, dst)
	}
	if err != nil {
		os.Remove(tmp)
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
