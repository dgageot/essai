package eval

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCampaignDefaults(t *testing.T) {
	files := fstest.MapFS{
		"campaign.yaml": file("run: {command: [cat]}\nscenarios: [hi.yaml]"),
		"hi.yaml":       file("input: hi\nexpect: {equals: hi}"),
	}

	c, err := LoadFS(files, "campaign.yaml")

	require.NoError(t, err)
	assert.Equal(t, 5*time.Minute, c.Timeout)
	assert.Equal(t, 1, c.Repeat)
	assert.Equal(t, OutputText, c.Output)
}

func TestCampaignPlan(t *testing.T) {
	for _, tc := range []struct {
		batch string
		calls int
	}{
		{"false", 12},
		{"true", 6},
	} {
		files := fstest.MapFS{
			"campaign.yaml": file(`scenarios: [one.yaml, two.yaml]
repeat: 3
run: {command: [cat]}
judge: {command: [judge], repeat: 2, batch: ` + tc.batch + `}`),
			"one.yaml":   file("input: hi\nfixture: files\nexpect: {criteria: [clear, polite], checks: {lint: [lint], test: [test]}}"),
			"two.yaml":   file("input: hi\nexpect: {equals: hi}"),
			"files/data": file("hello"),
		}
		c, err := LoadFS(files, "campaign.yaml")
		require.NoError(t, err)

		plan := c.Plan()

		assert.Equal(t, Plan{Attempts: 6, FixtureCopies: 3, CommandChecks: 6, JudgeCalls: tc.calls}, plan)
	}
}

func TestScenarioPatterns(t *testing.T) {
	files := fstest.MapFS{
		"campaign.yaml": file(`run: {command: [cat]}
scenarios: [cases/c.yaml, cases/*.yaml, cases/b.yaml]`),
	}
	for _, name := range []string{"c", "b", "a"} {
		files["cases/"+name+".yaml"] = file("input: hi\nexpect: {equals: hi}")
	}
	c, err := LoadFS(files, "campaign.yaml")
	require.NoError(t, err)

	report := c.Run(t.Context(), nil)

	var names []string
	for _, r := range report.Results {
		names = append(names, r.Scenario)
	}
	assert.Equal(t, []string{"c", "a", "b"}, names)
}

func TestRecursiveSelectorSkipsSavedCampaigns(t *testing.T) {
	files := fstest.MapFS{
		"essai.yaml": file(`run: {command: [cat]}
scenarios: ['**/*.yaml']
exclude: [essai.yaml]`),
		".essai/results/previous/campaign.yaml": file("not a scenario"),
		".essai/results/previous/metadata.json": file("{}"),
		"cases/campaign.yaml":                   file("input: hi\nexpect: {equals: hi}"),
	}

	c, err := LoadFS(files, "essai.yaml")

	require.NoError(t, err)
	require.Len(t, c.Scenarios, 1)
	assert.Equal(t, filepath.Join("cases", "campaign.yaml"), c.Scenarios[0].Path)
}

func TestLoadFSRejectsPathsOutsideRoot(t *testing.T) {
	for _, selector := range []string{"../cases/*.yaml", "/cases/*.yaml"} {
		files := fstest.MapFS{
			"essai.yaml":    file("run: {command: [cat]}\nscenarios: ['" + selector + "']"),
			"cases/hi.yaml": file("input: hi\nexpect: {equals: hi}"),
		}

		_, err := LoadFS(files, "essai.yaml")

		require.ErrorIs(t, err, fs.ErrInvalid, selector)
	}
}

func scenarioNames(c *Campaign) []string {
	var names []string
	for _, s := range c.Scenarios {
		names = append(names, s.Name)
	}
	return names
}

func TestCampaignDirectoryIsNotAPattern(t *testing.T) {
	for _, dir := range []string{"evals {v2}", "evals [v2]", "{a,b}", "plain"} {
		t.Run(dir, func(t *testing.T) {
			campaign := path.Join(dir, "campaign.yaml")
			files := fstest.MapFS{
				campaign: file(`run: {command: [cat]}
scenarios: [cases/a.yaml, 'cases/**/*.yaml', '../shared/*.yaml']
exclude: [cases/slow.yaml, 'cases/deep/skip/**', ../shared/e.yaml]`),
			}
			for _, name := range []string{
				"cases/a.yaml", "cases/slow.yaml", "cases/deep/b.yaml", "cases/deep/skip/c.yaml",
				"../shared/d.yaml", "../shared/e.yaml",
			} {
				files[path.Join(dir, name)] = file("input: hi\nexpect: {equals: hi}")
			}

			c, err := LoadFS(files, campaign)

			require.NoError(t, err)
			assert.Equal(t, []string{"a", "b", "d"}, scenarioNames(c))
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
	campaign := write(t, t.TempDir(), "campaign.yaml", "run: {command: [cat]}\n"+
		"scenarios: ['"+filepath.Join(cases, "*.yaml")+"', '"+filepath.Join(cases, "c.yaml")+"']\n"+
		"exclude: ['"+filepath.Join(cases, "b.yaml")+"', a.yaml]")

	c, err := Load(campaign)

	require.NoError(t, err)
	// A relative exclusion only applies below the campaign.
	assert.Equal(t, []string{"a", "c"}, scenarioNames(c))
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
			files := fstest.MapFS{
				"bad.yaml":   file(tc.config),
				"hi.yaml":    file("name: hi\ninput: hi\nexpect: {equals: hi}"),
				"hello.yaml": file("name: hi\ninput: hi\nexpect: {equals: hi}"),
			}

			_, err := LoadFS(files, "bad.yaml")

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
	files := fstest.MapFS{
		"campaign.yaml": file(`scenarios: [cases/**/*.yaml]
exclude: [cases/**/ignored.yaml]
tags:
  include: [coding]
  exclude: [slow]
run: {command: [cat]}`),
		"cases/nested/deep/good.yaml":    file("input: hi\ntags: [coding]\nexpect: {equals: hi}"),
		"cases/nested/deep/slow.yaml":    file("input: hi\ntags: [coding, slow]\nexpect: {equals: hi}"),
		"cases/nested/deep/ignored.yaml": file("invalid: definition"),
		"cases/other.yaml":               file("input: hi\ntags: [other]\nexpect: {equals: hi}"),
	}

	c, err := LoadFS(files, "campaign.yaml")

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
			files := fstest.MapFS{
				"campaign.yaml": file("scenarios: [case.yaml]\n" + tc.config),
				"case.yaml":     file("input: hi\nexpect: {equals: hi}"),
			}

			_, err := LoadFS(files, "campaign.yaml")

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
			files := fstest.MapFS{
				"campaign.yaml": file("run: {command: [cat]}\nscenarios: [case.yaml]\n" + line),
				"case.yaml":     file("input: hi\nexpect: {equals: hi}"),
			}

			_, err := LoadFS(files, "campaign.yaml")

			require.Error(t, err)
		})
	}
}
