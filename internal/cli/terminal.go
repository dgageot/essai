package cli

import (
	"io"
	"os"
	"strings"

	"charm.land/lipgloss/v2"
	"golang.org/x/term"

	"essai/internal/eval"
)

// Detect stdout and stderr separately: progress can be interactive while
// the report goes to a file. A zero terminal always produces plain text.
type terminal struct {
	interactive bool
	color       bool
	width       int
}

func newTerminal(out io.Writer) terminal {
	file, ok := out.(*os.File)
	if !ok || os.Getenv("CI") != "" || os.Getenv("TERM") == "dumb" || !term.IsTerminal(int(file.Fd())) {
		return terminal{}
	}

	width, _, _ := term.GetSize(int(file.Fd()))
	return terminal{interactive: true, color: os.Getenv("NO_COLOR") == "", width: width}
}

func newTextPrinter(out io.Writer) printer {
	return printer{w: out, terminal: newTerminal(out)}
}

func (t terminal) label(status eval.Status, text string) string {
	if !t.color {
		return text
	}

	style := lipgloss.NewStyle().Bold(true)
	switch status {
	case eval.StatusPass:
		style = style.Foreground(lipgloss.Green)
	case eval.StatusFail:
		style = style.Foreground(lipgloss.Yellow)
	case eval.StatusError:
		style = style.Foreground(lipgloss.Red)
	default:
		return text
	}

	return style.Render(text)
}

func (t terminal) countLabel(status eval.Status, n int, label string) string {
	if n == 0 {
		return label
	}

	return t.label(status, label)
}

func (t terminal) status(status eval.Status) string {
	return t.label(status, strings.ToUpper(string(status)))
}

func printable(r rune) rune {
	if r < 32 || r == 127 {
		return ' '
	}

	return r
}
