package ui

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"raf/internal/lib"
)

// launch opens a pdf in the viewer, detached: raf stays open, and the
// viewer outlives raf.
func (a *App) launch(path string) error {
	args := strings.Fields(a.conf().Opener)
	if a.conf().Opener == "auto" {
		if a.opener == nil {
			a.opener = autoOpener()
		}
		args = a.opener
	}
	if len(args) == 0 {
		return errors.New("no pdf viewer: set opener in config")
	}
	cmd := exec.Command(args[0], append(args[1:], path)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("opener: %v", err)
	}
	go cmd.Wait()
	return nil
}

// autoOpener is sioyek when its libraries are all there (the check from
// lf's open script), else zathura, else xdg-open.
func autoOpener() []string {
	if p, err := exec.LookPath("sioyek"); err == nil {
		cmd := exec.Command("ldd", p)
		cmd.Env = append(os.Environ(), "LC_ALL=C")
		if out, err := cmd.Output(); err == nil && !strings.Contains(string(out), "not found") {
			return []string{p}
		}
	}
	for _, n := range []string{"zathura", "xdg-open"} {
		if p, err := exec.LookPath(n); err == nil {
			return []string{p}
		}
	}
	return []string{}
}

// editNotes opens a paper's notes in $EDITOR. A new notes file starts
// with the paper's title.
func (a *App) editNotes(p *lib.Paper) {
	path := a.lib.NotesPath(p.Name)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(path, []byte("# "+p.Title+"\n\n"), 0o644); err != nil {
			a.fail(err)
			return
		}
	}
	a.edit(path)
}
