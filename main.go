// raf is a shelf for papers: browse, find, tag and read your PDFs.
package main

import (
	"fmt"
	"os"

	"golang.org/x/term"

	"raf/internal/ui"
)

func main() {
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		fmt.Fprintln(os.Stderr, "raf needs a terminal")
		os.Exit(1)
	}
	if err := ui.Run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "raf:", err)
		os.Exit(1)
	}
}
