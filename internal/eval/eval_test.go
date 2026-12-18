package eval

import (
	"os"
	"path/filepath"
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

func run(t *testing.T, campaign, scenario string) Result {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, "case.yaml", scenario)
	c, err := Load(write(t, dir, "essai.yaml", campaign+"\nscenarios: [case.yaml]\n"))
	require.NoError(t, err)
	report := c.Run(t.Context(), nil)
	require.Len(t, report.Results, 1)
	return report.Results[0]
}

func TestScenarioFixtureAndChecks(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "cases")
	fixture := filepath.Join(sub, "files")
	require.NoError(t, os.MkdirAll(fixture, 0o700))
	write(t, fixture, "greeting", "hello")
	write(t, sub, "greet.yaml", `name: Say hello
input: Greet me
fixture: files
expect:
  equals: hello
  checks:
    reply: [grep, -q, '"response":"hello"']
    original: [cmp, greeting, '{config_dir}/files/greeting']
`)
	c, err := Load(write(t, dir, "essai.yaml", `run:
  command: [cat, greeting]
scenarios: [cases/greet.yaml]
`))
	require.NoError(t, err)
	assert.Equal(t, 5*time.Minute, c.Timeout)
	assert.Equal(t, 1, c.Repeat)
	report := c.Run(t.Context(), nil)
	require.Len(t, report.Results, 1)
	assert.Equal(t, "pass", report.Results[0].Status)
	assert.Equal(t, "Say hello", report.Results[0].Scenario)
	assert.Equal(t, 3, report.Summary.ChecksPassed)
}

func TestScenarioPatterns(t *testing.T) {
	dir := t.TempDir()
	cases := filepath.Join(dir, "cases")
	require.NoError(t, os.Mkdir(cases, 0o700))
	for _, name := range []string{"c", "b", "a"} {
		write(t, cases, name+".yaml", `input: hi
expect: {equals: hi}`)
	}
	c, err := Load(write(t, dir, "campaign.yaml", `run: {command: [cat]}
scenarios: [cases/c.yaml, cases/*.yaml, cases/b.yaml]`))
	require.NoError(t, err)
	report := c.Run(t.Context(), nil)
	var names []string
	for _, r := range report.Results {
		names = append(names, r.Scenario)
	}
	assert.Equal(t, []string{"c", "a", "b"}, names)
}

func TestInvalidCampaigns(t *testing.T) {
	const agent = "run: {command: [cat]}\n"
	const scenarios = "scenarios: [hi.yaml]\n"
	for _, tc := range []struct{ name, config, detail string }{
		{"unknown field", agent + scenarios + "repeta: 3", "repeta"},
		{"unknown agent format", "run: {command: [cat], output: typo}\n" + scenarios, "unknown output"},
		{"old sandbox", agent + scenarios + "sandbox: {exec: [env]}", "sandbox"},
		{"old agents", "agents: {echo: {command: [cat]}}\n" + scenarios, "agents"},
		{"missing command", "run: {}\n" + scenarios, "command"},
		{"missing run", scenarios, "run"},
		{"empty setup command", agent + scenarios + "setup: [[]]", "setup step 1"},
		{"empty teardown command", agent + scenarios + "teardown: [[echo], []]", "teardown step 2"},
		{"empty check prefix", agent + scenarios + "check_prefix: []", "check_prefix"},
		{"no scenarios", agent, "scenario"},
		{"negative repeat", agent + scenarios + "repeat: -1", "positive"},
		{"campaign checks", agent + scenarios + "checks: {lint: [echo]}", "checks"},
		{"unmatched pattern", agent + "scenarios: [hi.yaml, missing/*.yaml]", "missing/*.yaml"},
		{"bad pattern", agent + "scenarios: ['[']", "scenario pattern"},
		{"inline scenario", agent + "scenarios: [{input: hi, expect: {equals: hi}}]", "string"},
		{"duplicate name", agent + "scenarios: [hi.yaml, hello.yaml]", "duplicate scenario"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, file := range []string{"hi.yaml", "hello.yaml"} {
				write(t, dir, file, "name: hi\ninput: hi\nexpect: {equals: hi}")
			}
			_, err := Load(write(t, dir, "bad.yaml", tc.config))
			require.ErrorContains(t, err, tc.detail)
		})
	}
}

func TestInvalidScenarios(t *testing.T) {
	for _, tc := range []struct{ name, scenario, detail string }{
		{"unknown expectation", "expect: {equal: hi}", "equal"},
		{"no checks", "name: hi", "no checks"},
		{"bad regex", "expect: {regex: ['[']}", "regexp"},
		{"no judge", "expect: {criteria: [polite]}", "judge"},
		{"empty command", "expect: {checks: {lint: []}}", "non-empty command"},
		{"empty name", "expect: {checks: {' ': [echo]}}", "empty check name"},
		{"run override", "run: {command: [echo]}", "run"},
		{"setup override", "setup: [[echo]]", "setup"},
		{"teardown override", "teardown: [[echo]]", "teardown"},
		{"sandbox override", "sandbox: {exec: [env]}", "sandbox"},
		{"judge override", "judge: {command: [true]}", "judge"},
		{"missing fixture", "expect: {equals: hi}\nfixture: missing", "fixture"},
		{"file fixture", "expect: {equals: hi}\nfixture: hi.yaml", "directory"},
		{"unused arguments", "expect: {equals: hi}\nargs: [one]", "{args}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, "hi.yaml", "input: hi\n"+tc.scenario)
			_, err := Load(write(t, dir, "campaign.yaml", "run: {command: [cat]}\nscenarios: [hi.yaml]"))
			require.ErrorContains(t, err, "hi.yaml")
			assert.ErrorContains(t, err, tc.detail)
		})
	}
}

func TestScenarioArgs(t *testing.T) {
	r := run(t, `run:
  command: [printf, '%s|%s|%s', '{args}', '{input}']`, `input: question
args: ['two words', '{input}']
expect:
  equals: 'two words|{input}|question'`)
	assert.Equal(t, "pass", r.Status)
	assert.Equal(t, []string{"two words", "{input}"}, r.Args)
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
	assert.Equal(t, "fail", r.Status)
	assert.Equal(t, "criteria", r.Checks[0].Kind)
	assert.Equal(t, "too terse", r.Checks[0].Reason)
}

func TestIncompleteVerdictIsError(t *testing.T) {
	r := run(t, `run: {command: [cat]}
judge: {command: [echo, '{"reason":"not sure"}']}
`, `input: hello
expect: {criteria: [polite]}`)
	require.Len(t, r.Checks, 1)
	assert.Equal(t, "error", r.Status)
	assert.Contains(t, r.Checks[0].Error, "must return")
}

func TestUnavailableEvidenceIsNotSuccess(t *testing.T) {
	r := run(t, `run: {command: [cat]}
`, `input: hello
expect: {tools: [], max_cost: 0}`)
	require.Len(t, r.Checks, 2)
	assert.Equal(t, "error", r.Status)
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
	assert.Equal(t, "fail", r.Status)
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
		{Scenario: "always", Status: "pass"},
		{Scenario: "always", Status: "pass"},
		{Scenario: "sometimes", Status: "fail"},
		{Scenario: "sometimes", Status: "pass"},
		{Scenario: "never", Status: "error"},
		{Scenario: "never", Status: "fail"},
	})
	assert.Equal(t, 1, s.Errors)
	assert.Equal(t, 3, s.Passed)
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
	assert.Equal(t, "pass", r.Status)
	require.Len(t, r.Checks, 3)
	assert.Equal(t, "correct", r.Checks[2].Reason)
	s := summarize(1, []Result{r})
	assert.Equal(t, 1, s.Criteria)
	assert.Equal(t, 1, s.CriteriaPassed)
}

func TestConfigRelativeAgent(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "agent config", "ready")
	write(t, dir, "ready.yaml", "input: status\nexpect: {equals: ready}")
	c, err := Load(write(t, dir, "essai.yaml", `run:
  command: [cat, '{config_dir}/agent config']
scenarios: [ready.yaml]`))
	require.NoError(t, err)
	report := c.Run(t.Context(), nil)
	require.Len(t, report.Results, 1)
	assert.Equal(t, "pass", report.Results[0].Status)
}
