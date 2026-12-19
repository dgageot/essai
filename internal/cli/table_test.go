package cli

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTerminalTable(t *testing.T) {
	for _, color := range []bool{true, false} {
		var buf bytes.Buffer
		p := printer{w: &buf, terminal: terminal{interactive: true, color: color, width: 34}}

		p.table([]string{"SCENARIO", "CHECKS"}, [][]string{{"salut 世界", "1"}, {"hello", "12"}}, 1)

		require.NoError(t, p.err)
		text := ansi.Strip(buf.String())
		assert.Contains(t, text, "╭")
		assert.Contains(t, text, "CHECKS")
		assert.Contains(t, text, "salut 世界")
		assert.Contains(t, text, "  1 │")
		assert.Contains(t, text, " 12 │")
		assert.Equal(t, color, text != buf.String())
		for line := range strings.Lines(text) {
			assert.LessOrEqual(t, ansi.StringWidth(line), p.width)
		}
	}
}

func TestNarrowTablePreservesValues(t *testing.T) {
	var buf bytes.Buffer
	p := printer{w: &buf, terminal: terminal{interactive: true, width: 10}}

	p.table([]string{"RUN", "STATUS"}, [][]string{{"full-run-id", "completed"}})

	require.NoError(t, p.err)
	assert.Contains(t, buf.String(), "RUN: full-run-id")
	assert.Contains(t, buf.String(), "STATUS: completed")
}

func TestRedirectedTable(t *testing.T) {
	var buf bytes.Buffer
	p := textPrinter(&buf)

	p.table([]string{"RUN", "STATUS"}, [][]string{{"one", "running"}})

	require.NoError(t, p.err)
	assert.Equal(t, "RUN  STATUS\none  running\n", buf.String())
}

func TestTableWriteError(t *testing.T) {
	for _, interactive := range []bool{true, false} {
		r, w := io.Pipe()
		require.NoError(t, r.Close())
		p := printer{w: w, terminal: terminal{interactive: interactive}}

		p.table([]string{"RUN"}, [][]string{{"one"}})

		require.ErrorIs(t, p.err, io.ErrClosedPipe)
	}
}
