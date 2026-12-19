package cli

import (
	"bytes"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"

	"essai/internal/eval"
)

func TestStatusColors(t *testing.T) {
	term := terminal{color: true}

	pass := term.verdictLabel(true, "")
	fail := term.verdictLabel(false, "")
	problem := term.verdictLabel(false, "failed to execute")

	assert.Equal(t, "PASS", ansi.Strip(pass))
	assert.Equal(t, "FAIL", ansi.Strip(fail))
	assert.Equal(t, "ERROR", ansi.Strip(problem))
	assert.Contains(t, pass, "\x1b[")
	assert.Contains(t, fail, "\x1b[")
	assert.Contains(t, problem, "\x1b[")
}

func TestReportWithoutColor(t *testing.T) {
	var buf bytes.Buffer
	p := textPrinter(&buf)

	p.result(eval.Result{Status: eval.StatusFail, Scenario: "one", Attempt: 1})
	p.summary(eval.Summary{Failed: 1, Runs: 1})

	assert.NotContains(t, buf.String(), "\x1b")
	assert.Contains(t, buf.String(), "0/1 passed, 1 failed, 0 errors")
}

func TestLiveLineWidth(t *testing.T) {
	var buf bytes.Buffer
	p := progress{printer: printer{w: &buf, terminal: terminal{color: true, width: 8}}}

	p.line(p.status(eval.StatusPass) + " 世界")

	assert.Equal(t, "PASS 世\n", ansi.Strip(buf.String()))
	assert.Contains(t, buf.String(), "\x1b[")
}
