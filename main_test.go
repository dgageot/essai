package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"essai/internal/eval"
)

func invoke(t *testing.T, action, config string, scenarios ...string) (int, string, string) {
	t.Helper()
	dir := t.TempDir()
	for i, scenario := range scenarios {
		path := filepath.Join(dir, fmt.Sprintf("case-%d.yaml", i))
		require.NoError(t, os.WriteFile(path, []byte(scenario), 0o600))
	}
	config += "\nscenarios: [case-*.yaml]\n"
	path := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(config), 0o600))
	var out, diagnostics bytes.Buffer
	code := cli(t.Context(), []string{action, path}, &out, &diagnostics)
	return code, out.String(), diagnostics.String()
}

func TestValidateDoesNotRun(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "marker")
	code, _, diag := invoke(t, "validate", `agents: {test: {command: [touch, '`+marker+`']}}`, "input: hi\nexpect: {equals: hi}")
	assert.Equal(t, 0, code, diag)
	assert.NoFileExists(t, marker)
}

func TestJSONReport(t *testing.T) {
	code, out, diag := invoke(t, "run", `agents:
  broken: {command: [sh, -c, 'echo oops >&2; exit 3']}
  echo: {command: [cat]}
repeat: 2
output: json`,
		"input: hello\nexpect: {equals: hello}",
		"input: bye\nexpect: {not_contains: [bye]}")
	assert.Equal(t, 2, code)
	assert.Empty(t, diag)
	var report eval.Report
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	require.Len(t, report.Results, 8)
	assert.Contains(t, report.Results[0].Error, "oops")
	require.Len(t, report.Summaries, 2)
	assert.Equal(t, 4, report.Summaries[0].Errors)
	assert.Equal(t, 2, report.Summaries[1].Passed)
	assert.Equal(t, 4, report.Summaries[1].Checks)
	assert.Equal(t, 2, report.Summaries[1].ChecksPassed)
}

func TestFailedCheck(t *testing.T) {
	code, out, diag := invoke(t, "run", `agents: {echo: {command: [cat]}}`, "input: hi\nexpect: {equals: hello}")
	assert.Equal(t, 1, code, diag)
	assert.Contains(t, out, `equals "hello"`)
	assert.Contains(t, out, "0/1 passed")
}

func TestExamples(t *testing.T) {
	for _, file := range []string{
		"examples/uppercase.yaml", "examples/codex.yaml", "examples/docker.yaml", "examples/docker-agent.yaml",
		"examples/compare.yaml", "examples/sbx.yaml", "examples/judge.yaml",
	} {
		var out, diag bytes.Buffer
		code := cli(t.Context(), []string{"validate", file}, &out, &diag)
		assert.Equal(t, 0, code, diag.String())
	}
	var out, diag bytes.Buffer
	code := cli(t.Context(), []string{"run", "examples/uppercase.yaml"}, &out, &diag)
	assert.Equal(t, 0, code, diag.String())
	assert.Contains(t, out.String(), "6/6 passed")
}

func TestMissingDefaultCampaign(t *testing.T) {
	t.Chdir(t.TempDir())
	var out, diag bytes.Buffer
	code := cli(t.Context(), []string{"run"}, &out, &diag)
	assert.Equal(t, 2, code)
	assert.Contains(t, diag.String(), "essai run <campaign.yaml>")
}

func TestProjectDefaultCampaign(t *testing.T) {
	t.Chdir(t.TempDir())
	require.NoError(t, os.WriteFile("essai.yaml", []byte(`agents: {echo: {command: [cat]}}
scenarios: [hi.yaml]`), 0o600))
	require.NoError(t, os.WriteFile("hi.yaml", []byte("input: hi\nexpect: {equals: hi}"), 0o600))
	var out, diag bytes.Buffer
	code := cli(t.Context(), []string{"run"}, &out, &diag)
	assert.Equal(t, 0, code, diag.String())
	assert.Contains(t, out.String(), "1/1 passed")
}

func TestInvalidScenarioStopsCampaignBeforeFirstRun(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "marker")
	code, out, diag := invoke(t, "run", `agents: {test: {command: [touch, '`+marker+`']}}`,
		"input: hi\nexpect: {equals: hi}",
		"input: bye\nexpect: {checks: [unknown]}")
	assert.Equal(t, 2, code)
	assert.Empty(t, out)
	assert.Contains(t, diag, "case-1.yaml")
	assert.Contains(t, diag, "unknown check")
	assert.NoFileExists(t, marker)
}
