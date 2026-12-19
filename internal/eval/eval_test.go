package eval

import (
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func write(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func file(content string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte(content)}
}

func run(t *testing.T, campaign, scenario string) Result {
	t.Helper()
	files := fstest.MapFS{
		"essai.yaml": file(campaign + "\nscenarios: [case.yaml]\n"),
		"case.yaml":  file(scenario),
	}
	c, err := LoadFS(files, "essai.yaml")
	require.NoError(t, err)
	report := c.Run(t.Context(), nil)
	require.Len(t, report.Results, 1)
	return report.Results[0]
}

// loadInvalid returns the error reported for an invalid scenario.
func loadInvalid(t *testing.T, scenario string) error {
	t.Helper()
	files := fstest.MapFS{
		"campaign.yaml": file("run: {command: [cat]}\nscenarios: [hi.yaml]"),
		"hi.yaml":       file("input: hi\n" + scenario),
	}
	_, err := LoadFS(files, "campaign.yaml")
	require.ErrorContains(t, err, "hi.yaml")
	return err
}

func TestCriteria(t *testing.T) {
	r := run(t, `run:
  command: [sh, -c, 'touch marker; cat']
judge:
  command:
    - sh
    - -ec
    - |
      test ! -e marker
      cat > prompt
      grep -q '"criterion":"polite"' prompt
      grep -q '"response":"hello"' prompt
      echo '{"passed":false,"reason":"too terse"}'
`, `input: hello
expect:
  criteria: [polite]
`)

	require.Len(t, r.Checks, 1)
	assert.Equal(t, StatusFail, r.Status)
	assert.Equal(t, "criteria", r.Checks[0].Kind)
	assert.Equal(t, "too terse", r.Checks[0].Reason)
}

func TestIncompleteVerdictIsError(t *testing.T) {
	r := run(t, `run: {command: [cat]}
judge: {command: [echo, '{"reason":"not sure"}']}
`, `input: hello
expect: {criteria: [polite]}`)

	require.Len(t, r.Checks, 1)
	assert.Equal(t, StatusError, r.Status)
	assert.Contains(t, r.Checks[0].Error, "must return")
}

func TestUnavailableEvidenceIsNotSuccess(t *testing.T) {
	r := run(t, `run: {command: [cat]}
`, `input: hello
expect: {tools: [], max_cost: 0}`)

	require.Len(t, r.Checks, 2)
	assert.Equal(t, StatusError, r.Status)
	assert.Contains(t, r.Checks[0].Error, "tool calls")
	assert.Contains(t, r.Checks[1].Error, "cost")
}

func TestScoring(t *testing.T) {
	r := run(t, `run:
  command: [echo, '{"response":"hello", "tools":["read", "write"], "cost":0.01}']
  output: json
`, `input: hi
expect:
  equals: hello
  contains: [hell]
  not_contains: [hello]
  regex: ['^he']
  tools: [read, read]
  max_cost: 0.01
  checks:
    no file: [sh, -c, 'echo unexpected; exit 1']
`)

	require.Len(t, r.Checks, 7)
	assert.Equal(t, StatusFail, r.Status)
	require.NotNil(t, r.Checks[4].F1)
	assert.InDelta(t, 0.5, *r.Checks[4].F1, 0.001)
	assert.Equal(t, "unexpected", r.Checks[6].Reason)

	s := summarize(1, []Result{r})

	assert.Equal(t, 4, s.ChecksPassed)
	assert.Equal(t, 7, s.Checks)
	require.NotNil(t, s.ReportedCost)
	assert.InDelta(t, 0.01, *s.ReportedCost, 0.001)
	require.NotNil(t, s.MeanToolF1)
	assert.InDelta(t, 0.5, *s.MeanToolF1, 0.001)
}

func TestRepeatMetrics(t *testing.T) {
	s := summarize(2, []Result{
		{Scenario: "always", Status: StatusPass},
		{Scenario: "always", Status: StatusPass},
		{Scenario: "sometimes", Status: StatusFail},
		{Scenario: "sometimes", Status: StatusPass},
		{Scenario: "never", Status: StatusError},
		{Scenario: "never", Status: StatusFail},
	})

	assert.Equal(t, 1, s.Errors)
	assert.Equal(t, 3, s.Passed)
	require.Len(t, s.Scenarios, 3)
	assert.Equal(t, ScenarioPassed, s.Scenarios[0].Status)
	assert.Equal(t, ScenarioFlaky, s.Scenarios[1].Status)
	assert.Equal(t, ScenarioInconclusive, s.Scenarios[2].Status)
	assert.InDelta(t, 2.0/3, s.PassAtK, 0.001)
	assert.InDelta(t, 1.0/3, s.PassAllK, 0.001)
}

func TestAgentAndJudgeEnvironments(t *testing.T) {
	r := run(t, `run:
  command: [env, ROLE=agent, sh, -c, 'touch marker; echo "$ROLE"']
check_prefix: [env, ROLE=checker]
judge:
  command: [env, ROLE=judge, sh, -c, 'test ! -e marker && test "$ROLE" = judge && echo ''{"passed":true,"reason":"correct"}''']
`, `input: What is your role?
expect:
  equals: agent
  checks:
    same workspace: [sh, -c, 'test -e marker && test "$ROLE" = checker']
  criteria: [correct role]
`)

	assert.Equal(t, StatusPass, r.Status)
	require.Len(t, r.Checks, 3)
	assert.Equal(t, "correct", r.Checks[2].Reason)

	s := summarize(1, []Result{r})

	assert.Equal(t, 1, s.Criteria)
	assert.Equal(t, 1, s.CriteriaPassed)
}

func summarize(k int, results []Result) Summary {
	a := newAccumulator(k, nil)
	for _, r := range results {
		a.add(r)
	}
	return a.finish(0, "")
}
