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
