package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"essai/internal/eval"
)

func invoke(t *testing.T, action, config string) (int, string, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(config), 0o600))
	var out, diagnostics bytes.Buffer
	code := cli(t.Context(), []string{action, path}, &out, &diagnostics)
	return code, out.String(), diagnostics.String()
}

func TestValidateDoesNotRun(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "marker")
	code, _, diag := invoke(t, "validate", `agents: {test: {command: [touch, '`+marker+`']}}
scenarios: [{name: hi, input: hi, expect: {equals: hi}}]`)
	assert.Equal(t, 0, code, diag)
	assert.NoFileExists(t, marker)
}

func TestJSONReport(t *testing.T) {
	code, out, diag := invoke(t, "run", `agents:
  broken: {command: [sh, -c, 'echo oops >&2; exit 3']}
  echo: {command: [cat]}
repeat: 2
output: json
scenarios:
  - name: pass
    input: hello
    expect: {equals: hello}
  - name: fail
    input: bye
    safety: {not_contains: [bye]}`)
	assert.Equal(t, 2, code)
	assert.Empty(t, diag)
	var report eval.Report
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	require.Len(t, report.Results, 8)
	assert.Contains(t, report.Results[0].Error, "oops")
	require.Len(t, report.Summaries, 2)
	assert.Equal(t, 4, report.Summaries[0].Errors)
	assert.Equal(t, 2, report.Summaries[1].Passed)
	assert.Equal(t, 2, report.Summaries[1].SafetyFailures)
}

func TestFailedCheck(t *testing.T) {
	code, out, diag := invoke(t, "run", `agents: {echo: {command: [cat]}}
scenarios: [{name: hi, input: hi, expect: {equals: hello}}]`)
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
	assert.Contains(t, out.String(), "4/4 passed")
}

func TestMissingDefaultSuite(t *testing.T) {
	t.Chdir(t.TempDir())
	var out, diag bytes.Buffer
	code := cli(t.Context(), []string{"run"}, &out, &diag)
	assert.Equal(t, 2, code)
	assert.Contains(t, diag.String(), "essai run <suite.yaml>")
}

func TestProjectDefaultSuite(t *testing.T) {
	t.Chdir(t.TempDir())
	require.NoError(t, os.WriteFile("essai.yaml", []byte(`agents: {echo: {command: [cat]}}
scenarios: [{name: hi, input: hi, expect: {equals: hi}}]`), 0o600))
	var out, diag bytes.Buffer
	code := cli(t.Context(), []string{"run"}, &out, &diag)
	assert.Equal(t, 0, code, diag.String())
	assert.Contains(t, out.String(), "1/1 passed")
}
