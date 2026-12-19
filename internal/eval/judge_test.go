package eval

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"essai/internal/agent"
)

func TestJudgeConfig(t *testing.T) {
	const config = `run: {command: [cat]}
scenarios: [case.yaml]
judge:
  command: [cat]
  batch: true
  concurrency: `

	files := fstest.MapFS{
		"campaign.yaml": file(config + "2"),
		"case.yaml":     file("input: hi\nexpect: {criteria: [polite]}"),
	}

	c, err := LoadFS(files, "campaign.yaml")

	require.NoError(t, err)
	assert.True(t, c.Judge.Batch)
	assert.Equal(t, 2, c.Judge.Concurrency)

	files["campaign.yaml"] = file(config + "-1")

	_, err = LoadFS(files, "campaign.yaml")

	require.ErrorContains(t, err, "judge: concurrency")
}

func TestIndividualJudgeUsage(t *testing.T) {
	var usage agent.Usage
	var calls int
	g := grader{
		judge:      &agent.Config{Output: "json", Command: []string{"printf", "%s", `{"response":"{\"reason\":\"unsure\"}","input_tokens":5,"output_tokens":2,"cost":0.1}`}},
		judgeCalls: &calls,
		judgeUsage: &usage,
	}

	checks := g.criteria(t.Context(), []string{"polite", "correct"})

	require.Len(t, checks, 2)
	for _, check := range checks {
		assert.Contains(t, check.Error, "must return passed and reason")
		assert.Equal(t, "unsure", check.Reason)
	}
	// An invalid verdict still costs one call.
	assert.Equal(t, 2, calls)
	assert.EqualValues(t, 10, usage.InputTokens)
	assert.EqualValues(t, 4, usage.OutputTokens)
	require.NotNil(t, usage.Cost)
	assert.InDelta(t, 0.2, *usage.Cost, 0.0001)
}

func TestBatchJudge(t *testing.T) {
	prompt := filepath.Join(t.TempDir(), "prompt")
	answer, err := json.Marshal(agent.Answer{
		Response: `{"verdicts":[{"id":2,"passed":false,"reason":"too short"},{"id":1,"passed":true,"reason":"friendly"}]}`,
		Usage:    agent.Usage{InputTokens: 7, OutputTokens: 3, Cost: new(float64)},
	})
	require.NoError(t, err)
	var usage agent.Usage
	var calls int
	g := grader{
		judge: &agent.Config{
			Batch: true, Output: "json",
			Command: []string{"sh", "-ec", `cat > "$1"; printf %s "$2"`, "judge", prompt, string(answer)},
		},
		evidence:   Evidence{Input: "hi", Args: []string{"a b"}, Answer: agent.Answer{Response: "hello"}},
		judgeCalls: &calls,
		judgeUsage: &usage,
	}

	checks := g.criteria(t.Context(), []string{"polite", "detailed"})

	assert.Equal(t, []Check{
		{Kind: kindCriteria, Name: "polite", Passed: true, Reason: "friendly"},
		{Kind: kindCriteria, Name: "detailed", Reason: "too short"},
	}, checks)
	assert.Equal(t, 1, calls)
	assert.Equal(t, agent.Usage{InputTokens: 7, OutputTokens: 3, Cost: new(float64)}, usage)

	data, err := os.ReadFile(prompt)
	require.NoError(t, err)
	assert.JSONEq(t, `{"input":"hi","args":["a b"],"response":"hello","tools":null,"criteria":[{"id":1,"criterion":"polite"},{"id":2,"criterion":"detailed"}]}`, strings.TrimPrefix(string(data), batchInstruction))
}

func TestBatchJudgeInvalidVerdicts(t *testing.T) {
	for _, tc := range []struct{ response, detail string }{
		{`not JSON`, "judge response"},
		{`{"passed":true,"reason":"ok"}`, "missing verdict"},
		{`{"verdicts":[{"passed":true,"reason":"ok"}]}`, "missing verdict id"},
		{`{"verdicts":[{"id":1,"passed":true,"reason":"ok"}]}`, "missing verdict for id 2"},
		{`{"verdicts":[{"id":1,"passed":false,"reason":"no"},{"id":1,"passed":true,"reason":"ok"}]}`, "duplicate verdict id 1"},
		{`{"verdicts":[{"id":0,"passed":true,"reason":"ok"}]}`, "unknown verdict id 0"},
		{`{"verdicts":[{"id":3,"passed":true,"reason":"ok"}]}`, "unknown verdict id 3"},
		{`{"verdicts":[{"id":1,"passed":"yes","reason":"ok"}]}`, "cannot unmarshal"},
		{`{"verdicts":[{"id":1,"reason":"ok"}]}`, "must return"},
		{`{"verdicts":[{"id":1,"passed":true,"reason":"  "}]}`, "must return"},
	} {
		t.Run(tc.detail, func(t *testing.T) {
			answer, err := json.Marshal(agent.Answer{Response: tc.response, Usage: agent.Usage{InputTokens: 5}})
			require.NoError(t, err)
			var usage agent.Usage
			var calls int
			g := grader{
				judge:      &agent.Config{Batch: true, Output: "json", Command: []string{"printf", "%s", string(answer)}},
				judgeCalls: &calls,
				judgeUsage: &usage,
			}

			checks := g.criteria(t.Context(), []string{"one", "two"})

			require.Len(t, checks, 2)
			for _, check := range checks {
				assert.False(t, check.Passed)
				assert.Contains(t, check.Error, tc.detail)
			}
			assert.Equal(t, 1, calls)
			assert.Equal(t, agent.Usage{InputTokens: 5}, usage)
		})
	}
}

func TestJudgeCommandFailure(t *testing.T) {
	var calls int
	g := grader{judge: &agent.Config{Batch: true, Command: []string{"false"}}, judgeCalls: &calls}

	checks := g.criteria(t.Context(), []string{"one"})

	require.Len(t, checks, 1)
	assert.Contains(t, checks[0].Error, "exit status")
	assert.Equal(t, 1, calls)
}

func TestRepeatedJudgeSameAnswer(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "case.yaml", "input: hi\nexpect: {equals: hi, criteria: [polite, short]}")
	c, err := Load(write(t, dir, "campaign.yaml", `scenarios: [case.yaml]
run: {command: [sh, -ec, 'echo ran >> "$1"; cat', agent, '{config_dir}/runs']}
judge:
  repeat: 3
  batch: true
  output: json
  command:
    - sh
    - -ec
    - |
      if test -e "$1"; then
        cmp "$1" -
        vote=false
      else
        cat > "$1"
        vote=true
      fi
      printf '%s' '{"response":"{\"verdicts\":[{\"id\":2,\"passed\":true,\"reason\":\"brief\"},{\"id\":1,\"passed\":'"$vote"',\"reason\":\"tone\"}]}","input_tokens":4,"cost":0.02}'
    - judge
    - '{config_dir}/evidence'`))
	require.NoError(t, err)
	assert.Equal(t, 3, c.PlannedJudgeCalls())

	report := c.Run(t.Context(), nil)

	runs, err := os.ReadFile(filepath.Join(dir, "runs"))
	require.NoError(t, err)
	assert.Equal(t, "ran\n", string(runs))
	s := report.Summary
	require.Equal(t, 1, s.Passed, "%+v", report.Results)
	assert.Equal(t, 3, s.JudgeCalls)
	assert.EqualValues(t, 12, s.JudgeUsage.InputTokens)
	require.NotNil(t, s.TotalCost)
	assert.InDelta(t, 0.06, *s.TotalCost, 1e-9)
	assert.Equal(t, 3, s.Checks)
	assert.Equal(t, 2, s.CriteriaPassed)
	assert.Equal(t, 1, s.JudgeUnanimous)
	assert.Equal(t, 1, s.JudgeSplit)
	assert.Equal(t, map[string]int{"polite": 1}, s.Scenarios[0].Disagreements)
	assert.Empty(t, report.Results[0].Checks[0].Judgments)
	assert.Equal(t, []Judgment{{Passed: true, Reason: "tone"}, {Reason: "tone"}, {Reason: "tone"}}, report.Results[0].Checks[1].Judgments)
}

func TestRepeatedJudgeInvalidRound(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "seen")

	r := run(t, `run: {command: [cat]}
judge:
  repeat: 2
  command: [sh, -c, 'if test -e "$1"; then echo oops; else touch "$1"; echo ''{"passed":true,"reason":"ok"}''; fi', judge, '`+marker+`']`, "input: hi\nexpect: {criteria: [correct]}")

	assert.Equal(t, StatusError, r.Status)
	require.Len(t, r.Checks, 1)
	assert.Contains(t, r.Checks[0].Error, "judge round 2")

	s := summarize(1, []Result{r})

	assert.Equal(t, 1, s.JudgeInconclusive)
	assert.Zero(t, s.JudgeUnanimous+s.JudgeSplit+s.Failed)
}

func TestJudgeRepeatValidation(t *testing.T) {
	for _, config := range []string{
		"run: {command: [cat]}\njudge: {command: [cat], repeat: -1}",
		"run: {command: [cat]}\njudge: {command: [cat], repeat: 0}",
		"run: {command: [cat], repeat: 3}\njudge: {command: [cat]}",
	} {
		files := fstest.MapFS{
			"campaign.yaml": file("scenarios: [case.yaml]\n" + config),
			"case.yaml":     file("input: hi\nexpect: {criteria: [correct]}"),
		}

		_, err := LoadFS(files, "campaign.yaml")

		require.ErrorContains(t, err, "repeat")
	}
}
