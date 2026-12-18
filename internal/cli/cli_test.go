package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"essai/internal/eval"
)

func invoke(t *testing.T, action, config string, scenarios ...string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	for i, scenario := range scenarios {
		path := filepath.Join(dir, fmt.Sprintf("case-%d.yaml", i))
		require.NoError(t, os.WriteFile(path, []byte(scenario), 0o600))
	}
	config += "\nscenarios: [case-*.yaml]\n"
	path := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(config), 0o600))
	var out bytes.Buffer
	err := Run(t.Context(), []string{action, path}, &out)
	return out.String(), err
}

func TestValidateDoesNotRun(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "marker")
	_, err := invoke(t, "validate", `setup: [[touch, '`+marker+`']]
run: {command: [cat]}`, "input: hi\nexpect: {equals: hi}")
	require.NoError(t, err)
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
		err := Run(t.Context(), []string{"validate", file}, &out)
		require.NoError(t, err)
	}
	var out bytes.Buffer
	err := Run(t.Context(), []string{"run", "examples/uppercase.yaml"}, &out)
	require.NoError(t, err)
	assert.Contains(t, out.String(), "6/6 passed")
}

func TestMissingDefaultCampaign(t *testing.T) {
	t.Chdir(t.TempDir())
	var out bytes.Buffer
	err := Run(t.Context(), []string{"run"}, &out)
	require.ErrorContains(t, err, "essai run <campaign.yaml>")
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
	var out bytes.Buffer
	require.NoError(t, Run(t.Context(), []string{"--help"}, &out))
	assert.Contains(t, out.String(), "Usage:")
	out.Reset()
	require.ErrorContains(t, Run(t.Context(), []string{"unknown"}, &out), "invalid arguments")
	assert.Empty(t, out.String())
}

func TestCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := Run(ctx, []string{"run", "../../examples/uppercase.yaml"}, io.Discard)
	require.ErrorIs(t, err, context.Canceled)
}

func TestWriteError(t *testing.T) {
	r, w := io.Pipe()
	require.NoError(t, r.Close())
	err := Run(t.Context(), []string{"run", "../../examples/uppercase.yaml"}, w)
	require.ErrorIs(t, err, io.ErrClosedPipe)
}
