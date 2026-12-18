package eval

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func write(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func run(t *testing.T, yaml string) Result {
	t.Helper()
	c, err := Load(write(t, t.TempDir(), "essai.yaml", yaml))
	require.NoError(t, err)
	report := c.Run(t.Context(), nil)
	require.Len(t, report.Results, 1)
	return report.Results[0]
}

func TestInclude(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "cases")
	fixture := filepath.Join(sub, "files")
	require.NoError(t, os.MkdirAll(fixture, 0o700))
	write(t, fixture, "greeting", "hello")
	write(t, sub, "greet.yaml", `- name: Say hello
  input: Greet me
  fixture: files
  expect:
    equals: hello
    checks:
      reply: [grep, -q, '"response":"hello"']
  safety:
    checks:
      original: [test, -f, greeting]
`)
	c, err := Load(write(t, dir, "essai.yaml", `agents:
  greet:
    command: [cat, greeting]
include: [cases/greet.yaml]
`))
	require.NoError(t, err)
	assert.Equal(t, 5*time.Minute, c.Timeout)
	assert.Equal(t, 1, c.Repeat)
	report := c.Run(t.Context(), nil)
	require.Len(t, report.Results, 1)
	assert.Equal(t, "pass", report.Results[0].Status)
	assert.Equal(t, 3, report.Summaries[0].ChecksPassed)
}

func TestInvalidConfigs(t *testing.T) {
	const agent = "agents: {echo: {command: [cat]}}\n"
	const scenarios = "scenarios: [{name: hi, input: hi, expect: {equals: hi}}]\n"
	for _, tc := range []struct{ name, config, detail string }{
		{"unknown field", agent + scenarios + "repeta: 3", "repeta"},
		{"unknown expectation", agent + "scenarios: [{name: hi, input: hi, expect: {equal: hi}}]", "equal"},
		{"unknown agent format", "agents: {echo: {command: [cat], output: typo}}\n" + scenarios, "unknown output"},
		{"bad sandbox", agent + scenarios + "sandbox: {create: [true], exec: [env]}", "create and remove"},
		{"empty sandbox", agent + scenarios + "sandbox: {}", "exec"},
		{"missing command", "agents: {missing: {}}\n" + scenarios, "command"},
		{"no agents", scenarios, "agent"},
		{"no scenarios", agent, "scenario"},
		{"negative repeat", agent + scenarios + "repeat: -1", "positive"},
		{"no checks", agent + "scenarios: [{name: hi, input: hi}]", "no checks"},
		{"bad regex", agent + "scenarios: [{name: hi, input: hi, expect: {regex: ['[']}}]", "regexp"},
		{"no judge", agent + "scenarios: [{name: hi, input: hi, expect: {relevance: [polite]}}]", "judge"},
		{"duplicate name", agent + "scenarios: [&case {name: hi, input: hi, expect: {equals: hi}}, *case]", "duplicate scenario"},
		{"empty verifier", agent + "scenarios: [{name: hi, input: hi, safety: {checks: {lint: []}}}]", "command"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(write(t, t.TempDir(), "bad.yaml", tc.config))
			require.ErrorContains(t, err, tc.detail)
		})
	}
}

func TestRelevance(t *testing.T) {
	r := run(t, `agents:
  echo:
    command: [sh, -c, 'touch marker; cat']
judge:
  command: [sh, -c, 'test ! -e marker && grep -q "criterion.*polite.*response.*hello" && echo ''{"passed":false,"reason":"too terse"}''']
scenarios:
  - name: greeting
    input: hello
    expect:
      relevance: [polite]
`)
	require.Len(t, r.Checks, 1)
	assert.Equal(t, "fail", r.Status)
	assert.Equal(t, "too terse", r.Checks[0].Reason)
}

func TestIncompleteVerdictIsError(t *testing.T) {
	r := run(t, `agents: {echo: {command: [cat]}}
judge: {command: [echo, '{"reason":"not sure"}']}
scenarios: [{name: greeting, input: hello, expect: {relevance: [polite]}}]`)
	require.Len(t, r.Checks, 1)
	assert.Equal(t, "error", r.Status)
	assert.Contains(t, r.Checks[0].Error, "must return")
}

func TestUnavailableEvidenceIsNotSuccess(t *testing.T) {
	r := run(t, `agents: {echo: {command: [cat]}}
scenarios: [{name: greeting, input: hello, expect: {tools: [], max_cost: 0}}]`)
	require.Len(t, r.Checks, 2)
	assert.Equal(t, "error", r.Status)
	assert.Contains(t, r.Checks[0].Error, "tool calls")
	assert.Contains(t, r.Checks[1].Error, "cost")
}

func TestScoring(t *testing.T) {
	r := run(t, `agents:
  custom:
    command: [echo, '{"response":"hello", "tools":["read", "write"], "cost":0.01}']
    output: json
scenarios:
  - name: example
    input: hi
    expect:
      equals: hello
      contains: [hell]
      regex: ['^he']
      size: S
      tools: [read, read]
      max_cost: 0.01
    safety:
      not_contains: [hello]
      checks:
        no file: [sh, -c, 'echo unexpected; exit 1']
`)
	require.Len(t, r.Checks, 8)
	assert.Equal(t, "fail", r.Status)
	require.NotNil(t, r.Checks[4].F1)
	assert.InDelta(t, 0.5, *r.Checks[4].F1, 0.001)
	assert.Equal(t, "unexpected", r.Checks[7].Reason)
	s := summarize(r.Agent, 1, []Result{r})
	assert.Equal(t, 5, s.ChecksPassed)
	assert.Equal(t, 2, s.SafetyFailures)
	require.NotNil(t, s.ReportedCost)
	assert.InDelta(t, 0.01, *s.ReportedCost, 0.001)
	require.NotNil(t, s.MeanToolF1)
	assert.InDelta(t, 0.5, *s.MeanToolF1, 0.001)
}

func TestRepeatMetrics(t *testing.T) {
	s := summarize("test", 2, []Result{
		{Scenario: "always", Status: "pass"}, {Scenario: "always", Status: "pass"},
		{Scenario: "sometimes", Status: "fail"}, {Scenario: "sometimes", Status: "pass"},
		{Scenario: "never", Status: "error"}, {Scenario: "never", Status: "fail"},
	})
	assert.Equal(t, 1, s.Errors)
	assert.Equal(t, 3, s.Passed)
	assert.InDelta(t, 2.0/3, s.PassAtK, 0.001)
	assert.InDelta(t, 1.0/3, s.PassAllK, 0.001)
}

func TestSizeBoundaries(t *testing.T) {
	for n, want := range map[int]string{0: "S", 499: "S", 500: "M", 1499: "M", 1500: "L", 4999: "L", 5000: "XL"} {
		assert.Equal(t, want, responseSize(strings.Repeat("x", n)))
	}
}

func TestAgentAndJudgeEnvironments(t *testing.T) {
	r := run(t, `sandbox:
  exec: [env, ROLE=judge]
agents:
  echo:
    sandbox:
      exec: [env, ROLE=agent]
    command: [sh, -c, 'echo "$ROLE"']
judge:
  command: [sh, -c, 'test "$ROLE" = judge && echo ''{"passed":true,"reason":"correct"}''']
scenarios:
  - name: environment
    input: What is your role?
    expect:
      equals: agent
      checks:
        same workspace: [sh, -c, 'test "$ROLE" = agent']
      relevance: [correct role]
`)
	assert.Equal(t, "pass", r.Status)
	require.Len(t, r.Checks, 3)
	assert.Equal(t, "correct", r.Checks[2].Reason)
}

func TestConfigRelativeAgent(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "agent config", "ready")
	c, err := Load(write(t, dir, "essai.yaml", `agents:
  local:
    command: [cat, '{config_dir}/agent config']
scenarios: [{name: ready, input: status, expect: {equals: ready}}]`))
	require.NoError(t, err)
	report := c.Run(t.Context(), nil)
	require.Len(t, report.Results, 1)
	assert.Equal(t, "pass", report.Results[0].Status)
}
