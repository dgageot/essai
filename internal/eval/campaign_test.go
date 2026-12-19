package eval

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCampaignDefaults(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "hi.yaml", "input: hi\nexpect: {equals: hi}")

	c, err := Load(write(t, dir, "campaign.yaml", "run: {command: [cat]}\nscenarios: [hi.yaml]"))

	require.NoError(t, err)
	assert.Equal(t, 5*time.Minute, c.Timeout)
	assert.Equal(t, 1, c.Repeat)
	assert.Equal(t, OutputText, c.Output)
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

// scenarioNames loads a campaign and returns its scenarios in order.
func scenarioNames(t *testing.T, campaign string) []string {
	t.Helper()
	c, err := Load(campaign)
	require.NoError(t, err)
	var names []string
	for _, s := range c.Scenarios {
		names = append(names, s.Name)
	}
	return names
}

func TestCampaignDirectoryIsNotAPattern(t *testing.T) {
	for _, name := range []string{"evals {v2}", "evals [v2]", "{a,b}", "plain"} {
		t.Run(name, func(t *testing.T) {
			parent := t.TempDir()
			dir := filepath.Join(parent, name)
			for _, file := range []string{
				"cases/a.yaml", "cases/slow.yaml", "cases/deep/b.yaml", "cases/deep/skip/c.yaml",
				"../shared/d.yaml", "../shared/e.yaml",
			} {
				path := filepath.Join(dir, file)
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
				write(t, filepath.Dir(path), filepath.Base(path), "input: hi\nexpect: {equals: hi}")
			}

			names := scenarioNames(t, write(t, dir, "campaign.yaml", `run: {command: [cat]}
scenarios: [cases/a.yaml, 'cases/**/*.yaml', '../shared/*.yaml']
exclude: [cases/slow.yaml, 'cases/deep/skip/**', ../shared/e.yaml]`))

			assert.Equal(t, []string{"a", "b", "d"}, names)
		})
	}
}

func TestAbsoluteScenarioPatterns(t *testing.T) {
	dir := t.TempDir()
	cases := filepath.Join(dir, "cases")
	require.NoError(t, os.Mkdir(cases, 0o700))
	for _, name := range []string{"a", "b", "c"} {
		write(t, cases, name+".yaml", "input: hi\nexpect: {equals: hi}")
	}

	names := scenarioNames(t, write(t, t.TempDir(), "campaign.yaml", "run: {command: [cat]}\n"+
		"scenarios: ['"+filepath.Join(cases, "*.yaml")+"', '"+filepath.Join(cases, "c.yaml")+"']\n"+
		"exclude: ['"+filepath.Join(cases, "b.yaml")+"', a.yaml]"))

	// A relative exclusion only applies below the campaign.
	assert.Equal(t, []string{"a", "c"}, names)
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
	assert.Equal(t, StatusPass, report.Results[0].Status)
}

func TestFilterScenarios(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "cases", "nested", "deep")
	require.NoError(t, os.MkdirAll(sub, 0o700))
	write(t, sub, "good.yaml", "input: hi\ntags: [coding]\nexpect: {equals: hi}")
	write(t, sub, "slow.yaml", "input: hi\ntags: [coding, slow]\nexpect: {equals: hi}")
	write(t, sub, "ignored.yaml", "invalid: definition")
	write(t, dir, "cases/other.yaml", "input: hi\ntags: [other]\nexpect: {equals: hi}")

	c, err := Load(write(t, dir, "campaign.yaml", `scenarios: [cases/**/*.yaml]
exclude: [cases/**/ignored.yaml]
tags:
  include: [coding]
  exclude: [slow]
run: {command: [cat]}`))

	require.NoError(t, err)
	require.Len(t, c.Scenarios, 1)
	assert.Equal(t, "good", c.Scenarios[0].Name)
}

func TestCostLimitNeedsReportedCosts(t *testing.T) {
	const priced = "run: {command: [cat], output: json}\n"
	for _, tc := range []struct{ name, config, detail string }{
		{"text", "run: {command: [cat]}\nlimits: {cost: 1}", `run: output "text" does not report costs`},
		{"codex", "run: {command: [cat], output: codex}\nlimits: {cost: 1}", `run: output "codex" does not report costs`},
		{"judge", priced + "judge: {command: [cat]}\nlimits: {cost: 1}", `judge: output "text" does not report costs`},
		{"unknown format", "run: {command: [cat], output: typo}\nlimits: {cost: 1}", "unknown output"},
		{"not a number", priced + "limits: {cost: .nan}", "finite"},
		{"negative", priced + "limits: {cost: -1}", "finite"},
		{"json", priced + "limits: {cost: 1}", ""},
		{"docker-agent", "run: {command: [cat], output: docker-agent}\njudge: {command: [cat], output: json}\nlimits: {cost: 1}", ""},
		{"no cost limit", "run: {command: [cat], output: codex}\njudge: {command: [cat]}\nlimits: {errors: 1}", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, "case.yaml", "input: hi\nexpect: {equals: hi}")

			_, err := Load(write(t, dir, "campaign.yaml", "scenarios: [case.yaml]\n"+tc.config))

			if tc.detail == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.detail)
		})
	}
}

func TestInvalidConcurrencyAndLimits(t *testing.T) {
	for _, line := range []string{"concurrency: 0", "concurrency: -1", "limits: {rate: -1}", "limits: {errors: -1}", "limits: {duration: -1s}", "before: [[]]", "after: [[]]", "exclude: ['[']"} {
		t.Run(line, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, "case.yaml", "input: hi\nexpect: {equals: hi}")

			_, err := Load(write(t, dir, "campaign.yaml", "run: {command: [cat]}\nscenarios: [case.yaml]\n"+line))

			require.Error(t, err)
		})
	}
}
