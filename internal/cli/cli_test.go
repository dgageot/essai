package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"essai/internal/eval"
)

func invoke(t *testing.T, action, config string, scenarios ...string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	for i, scenario := range scenarios {
		path := filepath.Join(dir, fmt.Sprintf("case-%d.yaml", i))
		require.NoError(t, os.WriteFile(path, []byte(scenario), 0o600))
	}
	config += "\nscenarios: [case-*.yaml]\n"
	path := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(config), 0o600))
	var out bytes.Buffer
	err := Run(t.Context(), append(strings.Fields(action), path), &out)
	return out.String(), err
}

func TestValidateDoesNotRun(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "marker")

	out, err := invoke(t, "run --validate", `setup: [[touch, '`+marker+`']]
run: {command: [cat]}`, "input: hi\nexpect: {equals: hi}")

	require.NoError(t, err)
	assert.Contains(t, out, "Valid: 1 scenarios")
	assert.NoFileExists(t, marker)
}

func TestValidateArguments(t *testing.T) {
	t.Chdir(t.TempDir())
	marker := filepath.Join(t.TempDir(), "marker")
	require.NoError(t, os.WriteFile("essai.yaml", []byte("run: {command: [touch, '"+marker+"']}\nscenarios: [hi.yaml]"), 0o600))
	require.NoError(t, os.WriteFile("hi.yaml", []byte("input: hi\nexpect: {equals: hi}"), 0o600))

	// The option goes before or after the campaign, which stays optional.
	for _, args := range [][]string{{"run", "--validate"}, {"run", "--validate", "essai.yaml"}, {"run", "essai.yaml", "--validate"}} {
		var out bytes.Buffer

		err := Run(t.Context(), args, &out)

		require.NoError(t, err, args)
		assert.Contains(t, out.String(), "Valid: 1 scenarios", args)
	}

	for _, args := range [][]string{
		{"validate"},
		{"validate", "essai.yaml"},
		{"list", "--validate"},
		{"run", "--valid"},
		{"run", "--tag", "--validate"},
		{"run", "--case", "--validate"},
		{"run", "--validate=false"},
		{"run", "--validate=true"},
		{"run", "--case="},
		{"run", "--tag", " "},
		{"run", "--", "--validate"},
		{"run", "--validate", "essai.yaml", "essai.yaml"},
	} {
		var out bytes.Buffer

		err := Run(t.Context(), args, &out)

		require.ErrorIs(t, err, errInvalidArguments, args)
		assert.Empty(t, out.String(), args)
	}

	assert.NoFileExists(t, marker)
}

func TestJSONReport(t *testing.T) {
	out, err := invoke(t, "run", `run:
  command: [sh, -c, 'input=$(cat); if [ "$input" = broken ]; then echo oops >&2; exit 3; fi; echo "$input"']
repeat: 2
output: json`,
		"input: broken\nexpect: {equals: anything}",
		"input: hello\nexpect: {equals: hello}",
		"input: bye\nexpect: {not_contains: [bye]}")

	require.ErrorIs(t, err, ErrExecution)
	var report eval.Report
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	require.Len(t, report.Results, 6)
	assert.Contains(t, report.Results[0].Error, "oops")
	assert.Equal(t, 6, report.Summary.Runs)
	assert.Equal(t, 2, report.Summary.Errors)
	assert.Equal(t, 2, report.Summary.Passed)
	assert.Equal(t, 4, report.Summary.Checks)
	assert.Equal(t, 2, report.Summary.ChecksPassed)
}

func TestFailedCheck(t *testing.T) {
	out, err := invoke(t, "run", `run: {command: [cat]}`, "input: hi\nexpect: {equals: hello}")

	require.ErrorIs(t, err, ErrChecksFailed)
	assert.Contains(t, out, `equals "hello"`)
	assert.Contains(t, out, "0/1 passed")
}

func TestExamples(t *testing.T) {
	t.Chdir("../..")

	for _, file := range []string{
		"examples/uppercase.yaml", "examples/codex.yaml", "examples/docker.yaml", "examples/docker-agent.yaml",
		"examples/parallel.yaml", "examples/pi.yaml", "examples/sbx.yaml", "examples/judge.yaml",
	} {
		var out bytes.Buffer

		err := Run(t.Context(), []string{"run", "--validate", file}, &out)

		require.NoError(t, err)
	}

	var out bytes.Buffer
	path, err := filepath.Abs("examples/uppercase.yaml")
	require.NoError(t, err)
	t.Chdir(t.TempDir())

	err = Run(t.Context(), []string{"run", path}, &out)

	require.NoError(t, err)
	assert.Contains(t, out.String(), "6/6 passed")
}

func TestMissingDefaultCampaign(t *testing.T) {
	t.Chdir(t.TempDir())
	var out bytes.Buffer

	err := Run(t.Context(), []string{"run"}, &out)

	require.ErrorContains(t, err, "essai run <campaign.yaml>")

	err = Run(t.Context(), []string{"run", "--validate"}, &out)

	require.ErrorContains(t, err, "essai run --validate <campaign.yaml>")
}

func TestProjectDefaultCampaign(t *testing.T) {
	t.Chdir(t.TempDir())
	require.NoError(t, os.WriteFile("essai.yaml", []byte(`run: {command: [cat]}
scenarios: [hi.yaml]`), 0o600))
	require.NoError(t, os.WriteFile("hi.yaml", []byte("input: hi\nexpect: {equals: hi}"), 0o600))
	var out bytes.Buffer

	err := Run(t.Context(), []string{"run"}, &out)

	require.NoError(t, err)
	assert.Contains(t, out.String(), "1/1 passed")
}

func TestInvalidScenarioStopsCampaignBeforeFirstRun(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "marker")

	out, err := invoke(t, "run", `setup: [[touch, '`+marker+`']]
run: {command: [cat]}`,
		"input: hi\nexpect: {equals: hi}",
		"input: bye\nexpect: {checks: {lint: []}}")

	assert.Empty(t, out)
	require.ErrorContains(t, err, "case-1.yaml")
	require.ErrorContains(t, err, "non-empty command")
	assert.NoFileExists(t, marker)
}

func TestUsage(t *testing.T) {
	var out, diagnostics bytes.Buffer

	err := Run(t.Context(), []string{"--help"}, &out)

	require.NoError(t, err)
	help := out.String()
	for _, command := range []string{"run", "list", "history", "inspect", "resume", "retry", "compare"} {
		assert.Contains(t, help, "\n  essai "+command+" ")
	}
	assert.Contains(t, help, "\n  --validate ")
	assert.NotContains(t, help, "essai validate")
	for line := range strings.SplitSeq(help, "\n") {
		assert.LessOrEqual(t, len(line), 80, line)
	}

	// Without a command, the help replaces the report. Nothing ran, so it is
	// not a success.
	out.Reset()

	err = RunWithProgress(t.Context(), nil, &out, &diagnostics)

	require.ErrorIs(t, err, ErrUsage)
	assert.Empty(t, out.String())
	assert.Equal(t, help, diagnostics.String())

	err = Run(t.Context(), []string{"unknown"}, &out)

	require.ErrorContains(t, err, "invalid arguments")
	assert.Empty(t, out.String())
}

func TestCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	path, err := filepath.Abs("../../examples/uppercase.yaml")
	require.NoError(t, err)
	t.Chdir(t.TempDir())

	err = Run(ctx, []string{"run", path}, io.Discard)

	require.ErrorIs(t, err, context.Canceled)
}

func TestWriteError(t *testing.T) {
	r, w := io.Pipe()
	require.NoError(t, r.Close())
	path, err := filepath.Abs("../../examples/uppercase.yaml")
	require.NoError(t, err)
	t.Chdir(t.TempDir())

	err = Run(t.Context(), []string{"run", path}, w)

	require.ErrorIs(t, err, io.ErrClosedPipe)
}

func TestCommandHelp(t *testing.T) {
	for _, args := range [][]string{{"run", "--help"}, {"help", "run"}, {"run", "-h"}} {
		var out, diagnostics bytes.Buffer

		err := RunWithProgress(t.Context(), args, &out, &diagnostics)

		require.NoError(t, err)
		assert.Contains(t, out.String(), "essai run [campaign.yaml]")
		assert.Contains(t, out.String(), "--validate")
		assert.NotContains(t, out.String(), "--results")
		assert.Empty(t, diagnostics.String())
	}
}

func TestCommandSuggestion(t *testing.T) {
	var out, diagnostics bytes.Buffer

	err := RunWithProgress(t.Context(), []string{"inspec"}, &out, &diagnostics)

	require.ErrorIs(t, err, errInvalidArguments)
	require.ErrorContains(t, err, "inspect")
	assert.Empty(t, out.String())
	assert.Empty(t, diagnostics.String())
}
