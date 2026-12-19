package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"essai/internal/eval"
)

func commandOutput(t *testing.T, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	require.NoError(t, Run(t.Context(), args, &out))
	return out.String()
}

func TestHistoryAndInspect(t *testing.T) {
	t.Chdir(t.TempDir())

	history := commandOutput(t, "history")
	err := Run(t.Context(), []string{"inspect", "latest"}, io.Discard)

	assert.Contains(t, history, "No saved runs")
	require.ErrorContains(t, err, "no saved runs")

	writeScenarios(t, ".", "yes", "no")
	require.NoError(t, os.WriteFile("essai.yaml", []byte(`scenarios: ['**/*.yaml']
exclude: [essai.yaml]
run: {command: [echo, 'yes']}
output: jsonl`), 0o600))

	commandOutput(t, "run", "--validate")
	commandOutput(t, "list")

	assert.NoDirExists(t, eval.DefaultResults)

	_, first := saved(t, ErrChecksFailed, "run")
	// The previous run's campaign.yaml must not become another scenario.
	_, last := saved(t, nil, "run", "--case", "case-yes")

	firstID, lastID := filepath.Base(first), filepath.Base(last)
	assert.DirExists(t, filepath.Join(eval.DefaultResults, firstID))

	// History and inspection use only saved evidence.
	require.NoError(t, os.Remove("essai.yaml"))
	require.NoError(t, os.Remove("case-no.yaml"))

	history = commandOutput(t, "history")

	assert.Contains(t, history, firstID)
	assert.Contains(t, history, lastID)
	assert.Less(t, strings.Index(history, lastID), strings.Index(history, firstID))

	defaultRun := commandOutput(t, "inspect")
	byPath := commandOutput(t, "inspect", last)
	latest := commandOutput(t, "inspect", "latest")

	assert.Contains(t, defaultRun, lastID)
	assert.Equal(t, byPath, latest)

	failed := commandOutput(t, "inspect", firstID, "--failed")

	assert.Contains(t, failed, "FAIL case-no #1")
	assert.NotContains(t, failed, "PASS case-yes")
	assert.Contains(t, failed, `Input: "no"`)
	assert.Contains(t, failed, `Response: "yes"`)
	assert.Contains(t, failed, `FAIL equals "no"`)
	assert.Contains(t, failed, "Phase timings")

	selected := commandOutput(t, "inspect", firstID, "--case", "case-yes")

	assert.Contains(t, selected, "PASS case-yes")
	assert.NotContains(t, selected, "case-no")
}

func TestFilteredPlanAndRecovery(t *testing.T) {
	t.Chdir(t.TempDir())
	require.NoError(t, os.WriteFile("essai.yaml", []byte(`scenarios: [case-*.yaml]
tags: {exclude: [slow]}
results: custom
repeat: 4
run: {command: [cat]}`), 0o600))
	for name, tags := range map[string]string{"a": "[fast]", "b": "[fast, slow]", "c": "[other]"} {
		require.NoError(t, os.WriteFile("case-"+name+".yaml", []byte("tags: "+tags+"\ninput: hi\nexpect: {equals: hi}"), 0o600))
	}

	list := commandOutput(t, "list", "--tag", "fast", "--tag=other")

	assert.Contains(t, list, "case-a")
	assert.NotContains(t, list, "case-b")
	assert.Contains(t, list, "case-c")

	err := Run(t.Context(), []string{"run", "--case", "case-c", "--tag", "fast"}, io.Discard)

	require.ErrorContains(t, err, "no scenarios")

	args := []string{"run", "--tag", "fast", "essai.yaml", "--repeat=2", "--concurrency", "3", "--format", "jsonl"}

	plan := commandOutput(t, append(args, "--validate")...)

	assert.Contains(t, plan, "1 scenarios, 2 runs, concurrency 3")
	assert.NoDirExists(t, "custom")

	attempts, first := saved(t, nil, args...)

	require.Len(t, attempts, 2)
	assert.Equal(t, "case-a", attempts[0].Scenario)

	history := commandOutput(t, "history", "--results", "custom")

	assert.Contains(t, history, filepath.Base(first))

	for _, action := range []string{"resume", "retry"} {
		reused, next := saved(t, nil, action, "latest", "--results", "custom")

		assert.NotEqual(t, first, next)
		assert.Equal(t, attempts, reused)

		details := commandOutput(t, "inspect", "--results", "custom", filepath.Base(next))

		assert.Contains(t, details, "repeat 2, concurrency 3")
	}
}

func TestInvalidOptionsDoNotRun(t *testing.T) {
	t.Chdir(t.TempDir())
	writeScenarios(t, ".", "a")
	require.NoError(t, os.WriteFile("essai.yaml", []byte("scenarios: [case-a.yaml]\nrun: {command: [cat]}"), 0o600))

	for _, args := range []string{"run --repeat 0", "run --judge-repeat 0", "run --judge-repeat 2", "run --concurrency=-1", "run --tag --validate", "run --case=", "run --format bad", "list --repeat 1", "run --tag absent", "run --case absent", "inspect --tag fast", "run --validate=false"} {
		err := Run(t.Context(), strings.Fields(args), io.Discard)

		require.Error(t, err, args)
	}

	assert.NoDirExists(t, eval.DefaultResults)
}

func TestCaseSelectionAndJudgeAgreement(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, name := range []string{"a", "b", "c"} {
		require.NoError(t, os.WriteFile(name+".yaml", []byte("input: hi\nexpect: {criteria: [clear, polite]}"), 0o600))
	}
	// The judge rejects its first call, then passes the same evidence.
	require.NoError(t, os.WriteFile("essai.yaml", []byte(`scenarios: [a.yaml, b.yaml, c.yaml]
run: {command: [cat]}
judge:
  repeat: 2
  command:
    - sh
    - -ec
    - |
      if test -e "$1"; then
        echo '{"passed":true,"reason":"fine"}'
      else
        touch "$1"
        echo '{"passed":false,"reason":"vague"}'
      fi
    - judge
    - '{config_dir}/seen'`), 0o600))
	args := []string{"--case", "c", "--case=a", "--case", "a"}

	list := commandOutput(t, append([]string{"list"}, args...)...)

	assert.Contains(t, list, "2 scenarios, 2 runs")
	assert.NotContains(t, list, "b.yaml")
	assert.Contains(t, list, "8 judge calls")

	err := Run(t.Context(), []string{"run", "--case", "a", "--case", "oops"}, io.Discard)

	require.ErrorContains(t, err, "oops")

	args = append(args, "--judge-repeat", "3", "--format", "jsonl")

	plan := commandOutput(t, append([]string{"run", "--validate", "--repeat", "2"}, args...)...)

	assert.Contains(t, plan, "24 judge calls")
	assert.NoFileExists(t, "seen")

	attempts, first := saved(t, ErrChecksFailed, append([]string{"run"}, args...)...)

	require.Len(t, attempts, 2)
	assert.Equal(t, "a", attempts[0].Scenario)
	assert.Equal(t, "c", attempts[1].Scenario)
	assert.Equal(t, 6, attempts[0].JudgeCalls)
	assert.Equal(t, eval.StatusFail, attempts[0].Status)
	assert.Equal(t, eval.StatusPass, attempts[1].Status)

	reused, _ := saved(t, ErrChecksFailed, "resume", first)

	assert.Equal(t, attempts, reused)

	text := commandOutput(t, "inspect", "latest", "--case", "a", "--case", "c")

	assert.Contains(t, text, "Judge agreement: 75.0% (3 unanimous, 1 split, 0 inconclusive)")
	assert.Contains(t, text, "Judge #1 FAIL: vague")
	assert.Contains(t, text, "Judge #3 PASS: fine")
	assert.Contains(t, text, "PASS c #1")

	text = commandOutput(t, "inspect")

	assert.Contains(t, text, `a: judge split 1x on "clear"`)
}
