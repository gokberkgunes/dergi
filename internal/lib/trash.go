package lib

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Trash moves a paper's pdf, .raf and notes to the trash, the way file
// managers do (the XDG trash), so they can be put back.
func (l *Library) Trash(p *Paper) error {
	for _, f := range []string{p.PDF, l.RafPath(p.Name), l.NotesPath(p.Name)} {
		if f == "" {
			continue
		}
		if err := trash(f); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// TrashFile moves one file to the trash.
func TrashFile(path string) error { return trash(path) }

// trashDir is ~/.local/share/Trash.
func trashDir() string {
	d := os.Getenv("XDG_DATA_HOME")
	if d == "" {
		h, _ := os.UserHomeDir()
		d = filepath.Join(h, ".local", "share")
	}
	return filepath.Join(d, "Trash")
}

// trash moves one file to the trash, with the note that says where it
// came from.
func trash(path string) error {
	if _, err := os.Lstat(path); err != nil {
		return err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	dir := trashDir()
	for _, d := range []string{"files", "info"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			return err
		}
	}
	base := filepath.Base(abs)
	name := base
	for i := 2; ; i++ {
		info := filepath.Join(dir, "info", name+".trashinfo")
		f, err := os.OpenFile(info, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			ext := filepath.Ext(base)
			name = fmt.Sprintf("%s.%d%s", strings.TrimSuffix(base, ext), i, ext)
			continue
		}
		if err != nil {
			return err
		}
		u := (&url.URL{Path: abs}).EscapedPath()
		_, err = fmt.Fprintf(f, "[Trash Info]\nPath=%s\nDeletionDate=%s\n", u, time.Now().Format("2006-01-02T15:04:05"))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			err = move(abs, filepath.Join(dir, "files", name))
		}
		if err != nil {
			os.Remove(info)
		}
		return err
	}
}

// move renames a file, or copies it and removes the old one when it
// crosses disks.
func move(from, to string) error {
	if err := os.Rename(from, to); err == nil {
		return nil
	}
	if _, err := copyFile(from, to); err != nil {
		return err
	}
	return os.Remove(from)
}
