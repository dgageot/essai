package eval

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"essai/internal/agent"
)

func TestJudgeConfig(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "case.yaml", "input: hi\nexpect: {criteria: [polite]}")
	const config = `run: {command: [cat]}
scenarios: [case.yaml]
judge:
  command: [cat]
  batch: true
  concurrency: `
	c, err := Load(write(t, dir, "campaign.yaml", config+"2"))
	require.NoError(t, err)
	assert.True(t, c.Judge.Batch)
	assert.Equal(t, 2, c.Judge.Concurrency)
	_, err = Load(write(t, dir, "campaign.yaml", config+"-1"))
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
