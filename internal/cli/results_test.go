package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"essai/internal/eval"
)

// saved runs a command that saves its results. It returns the attempts that
// the command streamed, and the directory of the run.
func saved(t *testing.T, want error, args ...string) ([]eval.Result, string) {
	t.Helper()
	var out, diag bytes.Buffer
	err := RunWithProgress(t.Context(), args, &out, &diag)
	if want == nil {
		require.NoError(t, err)
	} else {
		require.ErrorIs(t, err, want)
	}
	assert.NotContains(t, diag.String(), "\033")
	var attempts []eval.Result
	for line := range strings.Lines(out.String()) {
		var r eval.Result
		require.NoError(t, json.Unmarshal([]byte(line), &r))
		attempts = append(attempts, r)
	}
	_, rest, ok := strings.Cut(diag.String(), "Results: ")
	require.True(t, ok)
	dir, _, _ := strings.Cut(rest, "\n")
	for _, name := range []string{"summary.json", "metadata.json", "campaign.yaml", "results.jsonl"} {
		assert.FileExists(t, filepath.Join(dir, name))
	}
	return attempts, dir
}

func writeScenarios(t *testing.T, dir string, inputs ...string) {
	t.Helper()
	for _, input := range inputs {
		scenario := "input: " + input + "\nexpect: {equals: " + input + "}"
		require.NoError(t, os.WriteFile(filepath.Join(dir, "case-"+input+".yaml"), []byte(scenario), 0o600))
	}
}

func TestRetryRerunsOnlyExecutionErrors(t *testing.T) {
	dir := t.TempDir()
	campaign := filepath.Join(dir, "campaign.yaml")
	require.NoError(t, os.WriteFile(campaign, []byte(`scenarios: [case-*.yaml]
results: results
output: jsonl
concurrency: 3
run:
  command:
    - sh
    - -c
    - |
      input=$(cat)
      echo "$input" >> "$1"
      case "$input" in
        wrong) echo nope ;;
        broken) test -f "$2" || exit 3 ;;
      esac
      echo "$input"
    - run
    - '{config_dir}/log'
    - '{config_dir}/fixed'`), 0o600))
	writeScenarios(t, dir, "good", "wrong", "broken")

	attempts, first := saved(t, ErrExecution, "run", campaign)

	require.Len(t, attempts, 3)

	// The sandbox is repaired. The agent that answers "nope" is not.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "fixed"), nil, 0o600))

	attempts, second := saved(t, ErrChecksFailed, "retry", first)

	require.Len(t, attempts, 3)
	assert.NotEqual(t, first, second)

	// Only the attempt that could not run got a second try.
	log, err := os.ReadFile(filepath.Join(dir, "log"))
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(string(log), "good"))
	assert.Equal(t, 1, strings.Count(string(log), "wrong"))
	assert.Equal(t, 2, strings.Count(string(log), "broken"))

	data, err := os.ReadFile(filepath.Join(second, "summary.json"))
	require.NoError(t, err)
	var summary eval.Summary
	require.NoError(t, json.Unmarshal(data, &summary))
	assert.Equal(t, 2, summary.Reused)
	assert.Equal(t, 2, summary.Passed)
	assert.Equal(t, 1, summary.Failed)
	assert.Zero(t, summary.Errors)
	assert.True(t, summary.Complete)
}

func TestCompareTwoCampaigns(t *testing.T) {
	dir := t.TempDir()
	writeScenarios(t, dir, "easy", "hard")
	const shared = "scenarios: [case-*.yaml]\nresults: results\noutput: jsonl\n"
	weak := filepath.Join(dir, "weak.yaml")
	require.NoError(t, os.WriteFile(weak, []byte(shared+`run:
  command: [sh, -c, 'input=$(cat); if [ "$input" = hard ]; then echo unsure; else echo "$input"; fi']`), 0o600))
	strong := filepath.Join(dir, "strong.yaml")
	require.NoError(t, os.WriteFile(strong, []byte(shared+"run: {command: [cat]}"), 0o600))

	_, baseline := saved(t, ErrChecksFailed, "run", weak)
	_, candidate := saved(t, nil, "run", strong)

	var out bytes.Buffer

	err := Run(t.Context(), []string{"compare", baseline, candidate}, &out)

	require.NoError(t, err)
	assert.Contains(t, out.String(), "case-hard: improved 0 -> 1 passes")
	assert.Contains(t, out.String(), "2 matched, 1 improved, 0 regressed, 1 unchanged")
	assert.Contains(t, out.String(), "+50.0 pp")
}

func TestResumeInterrupted(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "campaign.yaml")
	require.NoError(t, os.WriteFile(file, []byte(`scenarios: [case.yaml]
repeat: 3
results: results
output: json
run:
  command: [sh, -c, 'echo ran >> "$1"; cat', run, '{config_dir}/log']`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "case.yaml"), []byte("input: hi\nexpect: {equals: hi}"), 0o600))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var out bytes.Buffer

	err := RunWithProgress(ctx, []string{"run", file}, &out, interruptWriter{cancel})

	require.ErrorIs(t, err, context.Canceled)
	var report eval.Report
	require.NoError(t, json.Unmarshal(out.Bytes(), &report))
	assert.False(t, report.Summary.Complete)
	require.Len(t, report.Results, 1)
	assert.Equal(t, 1, report.Results[0].Attempt)
	assert.Equal(t, 2, report.Summary.NotStarted)

	paths, err := filepath.Glob(filepath.Join(dir, "results", "*"))
	require.NoError(t, err)
	require.Len(t, paths, 1)
	out.Reset()

	err = Run(t.Context(), []string{"resume", paths[0]}, &out)

	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(out.Bytes(), &report))
	assert.True(t, report.Summary.Complete)
	assert.Equal(t, 3, report.Summary.Passed)
	assert.Equal(t, 1, report.Summary.Reused)
	require.Len(t, report.Results, 3)
	for i, r := range report.Results {
		assert.Equal(t, i+1, r.Attempt)
	}

	log, err := os.ReadFile(filepath.Join(dir, "log"))
	require.NoError(t, err)
	assert.Equal(t, "ran\nran\nran\n", string(log))
}

type interruptWriter struct{ cancel context.CancelFunc }

func (w interruptWriter) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("[1/3]")) {
		w.cancel()
	}
	return len(p), nil
}

func TestList(t *testing.T) {
	var out bytes.Buffer

	err := Run(t.Context(), []string{"list", "../../examples/codex.yaml"}, &out)

	require.NoError(t, err)
	assert.Contains(t, out.String(), "convert a file")
	assert.Contains(t, out.String(), "1 fixture copies, 2 command checks")

	err = Run(t.Context(), []string{"compare", "one"}, io.Discard)

	require.Error(t, err)
}

func TestLiveDisplay(t *testing.T) {
	var buf bytes.Buffer
	p := newProgress(&buf, &eval.Campaign{Scenarios: []eval.Scenario{{Name: "one"}}, Repeat: 1, Concurrency: 1})
	p.width = 90
	key := eval.Key{Scenario: "one", Attempt: 1}

	p.event(eval.Event{Key: key, Phase: eval.PhaseRun, Time: time.Now()})
	p.event(eval.Event{})

	assert.Contains(t, buf.String(), "one #1")

	p.event(eval.Event{Key: key, Result: &eval.Result{Scenario: "one", Attempt: 1, Status: eval.StatusPass}})
	p.clear()

	assert.Contains(t, buf.String(), "100%")
	assert.Contains(t, buf.String(), "1 passed")
	assert.Empty(t, p.active)
}

func TestCompareRegressionGate(t *testing.T) {
	t.Chdir(t.TempDir())
	writeScenarios(t, ".", "a", "b")
	const config = "scenarios: [case-*.yaml]\noutput: jsonl\nrun: {command: "
	require.NoError(t, os.WriteFile("strong.yaml", []byte(config+"[cat]}"), 0o600))
	require.NoError(t, os.WriteFile("weak.yaml", []byte(config+"[echo, a]}"), 0o600))
	_, first := saved(t, nil, "run", "strong.yaml")
	saved(t, ErrChecksFailed, "run", "weak.yaml")
	args := []string{"compare", filepath.Base(first), "latest"}

	text := commandOutput(t, args...)

	assert.Contains(t, text, "1 regressed")
	assert.Contains(t, text, "-50.0 pp")
	assert.Contains(t, text, "not significant")

	text = commandOutput(t, append(args, "--max-regression", "0.5")...)

	assert.Contains(t, text, "gate: PASS")

	for _, gate := range []string{"--fail-on-regression", "--max-regression=0.49"} {
		var out bytes.Buffer

		err := Run(t.Context(), append(args, gate, "--format", "markdown"), &out)

		require.ErrorIs(t, err, ErrChecksFailed)
		assert.Contains(t, out.String(), "| Pass rate | 100.0% | 50.0% | -50.0 pp |")
		assert.Contains(t, out.String(), "gate: FAIL")
	}

	for _, bad := range []string{"NaN", "1.01", "-1"} {
		err := Run(t.Context(), append(args, "--max-regression="+bad), io.Discard)

		require.ErrorIs(t, err, errInvalidArguments)
	}
}

func TestCompareReliability(t *testing.T) {
	t.Chdir(t.TempDir())
	writeScenarios(t, ".", "a", "b")
	const config = "scenarios: [case-*.yaml]\nrepeat: 2\noutput: jsonl\n"
	require.NoError(t, os.WriteFile("strong.yaml", []byte(config+"run: {command: [cat]}"), 0o600))
	require.NoError(t, os.WriteFile("weak.yaml", []byte(config+`run:
  command: [sh, -ec, 'if test -e "$1"; then echo wrong; else touch "$1"; cat; fi', agent, '{config_dir}/seen']`), 0o600))
	_, first := saved(t, nil, "run", "strong.yaml")
	saved(t, ErrChecksFailed, "run", "weak.yaml")

	out := commandOutput(t, "compare", first, "latest", "--format", "markdown")

	assert.Contains(t, out, "| Pass rate | 100.0% | 25.0% | -75.0 pp |")
	assert.Contains(t, out, "| pass@2 | 100.0% | 50.0% | -50.0 pp |")
	assert.Contains(t, out, "| pass^2 | 100.0% | 0.0% | -100.0 pp |")
}
