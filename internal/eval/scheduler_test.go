package eval

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func campaignForTest(t *testing.T, config string, names ...string) *Campaign {
	t.Helper()
	dir := t.TempDir()
	for _, name := range names {
		write(t, dir, "scenario-"+name+".yaml", "name: "+name+"\ninput: hi\nexpect: {equals: hi}")
	}
	c, err := Load(write(t, dir, "campaign.yaml", "scenarios: [scenario-*.yaml]\n"+config))
	require.NoError(t, err)
	return c
}

func TestRoundsAndCollectionOrder(t *testing.T) {
	c := campaignForTest(t, "repeat: 2\nrun: {command: [cat]}", "a", "b")
	assert.Equal(t, 1, c.Concurrency)
	var order []Key

	report := c.Run(t.Context(), func(r Result) { order = append(order, r.Key()) })

	assert.Equal(t, []Key{{"a", 1}, {"b", 1}, {"a", 2}, {"b", 2}}, order)
	var collected []Key
	for _, r := range report.Results {
		collected = append(collected, r.Key())
	}
	assert.Equal(t, []Key{{"a", 1}, {"a", 2}, {"b", 1}, {"b", 2}}, collected)
}

func TestSchedulerBoundAndHooks(t *testing.T) {
	c := campaignForTest(t, `concurrency: 3
repeat: 4
timeout: 5s
before:
  - [sh, -c, 'echo before >> "$1"', before, '{config_dir}/log']
setup:
  - [touch, ready]
run:
  command: [sh, -c, 'test -f ready && cat']
teardown:
  - [rm, ready]
after:
  - [sh, -c, 'echo after >> "$1"', after, '{config_dir}/log']`, "a", "b", "c")
	active, peak := 0, 0
	phases := map[Key][]Phase{}

	report, err := c.Execute(t.Context(), Options{OnEvent: func(e Event) error {
		phases[e.Key] = append(phases[e.Key], e.Phase)
		if e.Phase == PhaseFixture {
			active++
			peak = max(peak, active)
		}
		if e.Result != nil {
			active--
			assert.Contains(t, e.Result.Timings, PhaseTeardown)
		}
		return nil
	}})

	require.NoError(t, err)
	assert.Empty(t, report.Results)
	assert.Equal(t, 12, report.Summary.Passed)
	assert.Len(t, phases, 12)
	for _, steps := range phases {
		assert.Equal(t, []Phase{PhaseFixture, PhaseSetup, PhaseRun, PhaseChecks, PhaseTeardown, PhaseDone}, steps)
	}
	assert.Zero(t, active)
	assert.Equal(t, 3, peak)

	data, err := os.ReadFile(filepath.Join(filepath.Dir(c.Path), "log"))
	require.NoError(t, err)
	assert.Equal(t, "before\nafter\n", string(data))
}

func TestParallelCancelDrainsWorkers(t *testing.T) {
	c := campaignForTest(t, `concurrency: 3
repeat: 5
run: {command: [sleep, '30']}
teardown:
  - [touch, '{config_dir}/{name}']
after:
  - [touch, '{config_dir}/after']`, "a", "b", "c", "d")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := 0

	report, err := c.Execute(ctx, Options{OnEvent: func(e Event) error {
		if e.Phase == PhaseRun {
			started++
			if started == 3 {
				cancel()
			}
		}
		return nil
	}})

	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 3, report.Summary.Interrupted)
	assert.Equal(t, 17, report.Summary.NotStarted)
	assert.False(t, report.Summary.Complete)
	assert.Zero(t, report.Summary.Flaky)

	files, err := filepath.Glob(filepath.Join(filepath.Dir(c.Path), "essai-*"))
	require.NoError(t, err)
	assert.Len(t, files, 3)
	assert.FileExists(t, filepath.Join(filepath.Dir(c.Path), "after"))
}

func TestBeforeFailureStillRunsAfter(t *testing.T) {
	c := campaignForTest(t, `before: [[false]]
after: [[touch, '{config_dir}/after']]
run: {command: [cat]}`, "a")

	report, err := c.Execute(t.Context(), Options{})

	require.ErrorContains(t, err, "before step 1")
	assert.FileExists(t, filepath.Join(filepath.Dir(c.Path), "after"))
	assert.Equal(t, 1, report.Summary.NotStarted)
}

func TestLimits(t *testing.T) {
	for _, tc := range []struct{ limit, command, reason string }{
		{"errors: 1", "command: [false]", "error limit"},
		{"cost: 0.1", `command: [echo, '{"response":"hi","cost":0.12}'], output: json`, "cost limit"},
		{"duration: 100ms", "command: [sleep, '30']", "deadline exceeded"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			c := campaignForTest(t, "limits: {"+tc.limit+"}\nrun: {"+tc.command+"}", "a", "b", "c")

			report, err := c.Execute(t.Context(), Options{})

			require.ErrorContains(t, err, tc.reason)
			assert.False(t, report.Summary.Complete)
			assert.Equal(t, 2, report.Summary.NotStarted)
			assert.Less(t, report.Summary.PassAtK, 1.0)
		})
	}
}

func TestCostLimitStopsWhenACostIsMissing(t *testing.T) {
	const limit = "limits: {cost: 100}\n"
	const priced = `run: {command: [echo, '{"response":"hi","cost":0.01}'], output: json}`
	for _, tc := range []struct {
		name     string
		campaign *Campaign
	}{
		{"agent", campaignForTest(t, limit+`run: {command: [echo, '{"response":"hi","input_tokens":5000000}'], output: json}`, "a", "b", "c")},
		{"judge", judged(t, limit+priced+`
judge: {command: [echo, '{"response":"{\"passed\":true,\"reason\":\"yes\"}"}'], output: json}`, "a", "b", "c")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report, err := tc.campaign.Execute(t.Context(), Options{Collect: true})

			require.ErrorContains(t, err, "cost limit cannot be enforced: a #1 reported no cost")
			assert.Equal(t, 2, report.Summary.NotStarted)
			// The attempt itself is not at fault.
			require.Len(t, report.Results, 1)
			assert.Equal(t, StatusPass, report.Results[0].Status, "%+v", report.Results[0])
		})
	}

	// Attempts that report their cost run until the limit.
	c := campaignForTest(t, limit+priced, "a", "b", "c")

	report, err := c.Execute(t.Context(), Options{})

	require.NoError(t, err)
	assert.Equal(t, 3, report.Summary.Passed)
}

func TestLaunchRate(t *testing.T) {
	c := campaignForTest(t, "limits: {rate: 20}\nconcurrency: 3\nrun: {command: [cat]}", "a", "b", "c")
	start := time.Now()

	report, err := c.Execute(t.Context(), Options{})

	require.NoError(t, err)
	assert.Equal(t, 3, report.Summary.Passed)
	assert.GreaterOrEqual(t, time.Since(start), 100*time.Millisecond)
}

func TestOutputFailureStopsScheduling(t *testing.T) {
	c := campaignForTest(t, "run: {command: [cat]}", "a", "b")
	failure := errors.New("disk full")

	report, err := c.Execute(t.Context(), Options{OnEvent: func(e Event) error {
		if e.Result != nil {
			return failure
		}
		return nil
	}})

	require.ErrorIs(t, err, failure)
	assert.Equal(t, 1, report.Summary.NotStarted)
}

func TestReliability(t *testing.T) {
	s := summarize(2, []Result{{Scenario: "a", Status: StatusPass}, {Scenario: "a", Status: StatusFail}, {Scenario: "b", Status: StatusPass}, {Scenario: "b", Status: StatusError}})

	assert.Equal(t, 1, s.Flaky)
	assert.Equal(t, 1, s.Inconclusive)
}

func TestSharedJudgeLimitAndUsage(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "case.yaml", `input: hi
expect: {criteria: [polite, short]}`)
	c, err := Load(write(t, dir, "campaign.yaml", `scenarios: [case.yaml]
repeat: 5
concurrency: 5
run:
  command: [echo, '{"response":"hi","cost":0.1}']
  output: json
judge:
  concurrency: 1
  batch: true
  output: json
  command:
    - sh
    - -ec
    - |
      mkdir "$1"
      sleep 0.02
      rmdir "$1"
      echo '{"response":"{\"verdicts\":[{\"id\":1,\"passed\":true,\"reason\":\"yes\"},{\"id\":2,\"passed\":true,\"reason\":\"yes\"}]}","cost":0.02,"input_tokens":3}'
    - judge
    - '{config_dir}/exclusive'`))
	require.NoError(t, err)

	report, err := c.Execute(t.Context(), Options{Collect: true})

	require.NoError(t, err)
	s := report.Summary
	require.Equal(t, 5, s.Passed, "%+v", report.Results)
	assert.Equal(t, 5, s.JudgeCalls)
	assert.Equal(t, 10, s.CriteriaPassed)
	assert.EqualValues(t, 15, s.JudgeUsage.InputTokens)
	require.NotNil(t, s.TotalCost)
	assert.InDelta(t, 0.6, *s.TotalCost, 0.0001)
	for _, r := range report.Results {
		assert.Contains(t, r.Timings, PhaseJudge)
	}
}

// judged loads a campaign whose scenarios all have one criterion.
func judged(t *testing.T, config string, names ...string) *Campaign {
	t.Helper()
	files := fstest.MapFS{"campaign.yaml": file("scenarios: [scenario-*.yaml]\n" + config)}
	for _, name := range names {
		files["scenario-"+name+".yaml"] = file("name: " + name + "\ninput: hi\nexpect: {criteria: [polite]}")
	}
	c, err := LoadFS(files, "campaign.yaml")
	require.NoError(t, err)
	return c
}

func TestJudgeWaitDoesNotConsumeTheTimeout(t *testing.T) {
	c := judged(t, `run: {command: [cat]}
concurrency: 5
timeout: 1s
judge:
  concurrency: 1
  command: [sh, -c, 'sleep 0.3; echo "{\"passed\":true,\"reason\":\"yes\"}"']`, "a", "b", "c", "d", "e")
	phases := map[Key][]Phase{}

	report, err := c.Execute(t.Context(), Options{Collect: true, OnEvent: func(e Event) error {
		phases[e.Key] = append(phases[e.Key], e.Phase)
		return nil
	}})

	require.NoError(t, err)
	require.Equal(t, 5, report.Summary.Passed, "%+v", report.Results)

	// The judge takes one attempt at a time, so the last attempt waits for
	// longer than its timeout. Only its own work counts.
	var longest int64
	for _, r := range report.Results {
		longest = max(longest, r.Timings[PhaseJudgeWait])
	}
	assert.Greater(t, longest, c.Timeout.Milliseconds())
	for _, steps := range phases {
		assert.Equal(t, []Phase{PhaseFixture, PhaseSetup, PhaseRun, PhaseChecks, PhaseJudgeWait, PhaseJudge, PhaseTeardown, PhaseDone}, steps)
	}
}

func TestTimeoutStillBoundsTheJudge(t *testing.T) {
	c := judged(t, `run: {command: [cat]}
concurrency: 2
timeout: 300ms
judge:
  concurrency: 1
  command: [sleep, '30']`, "a", "b")

	report, err := c.Execute(t.Context(), Options{Collect: true})

	require.NoError(t, err)
	require.Equal(t, 2, report.Summary.Errors, "%+v", report.Results)
	for _, r := range report.Results {
		assert.Contains(t, r.Error, "deadline exceeded")
		assert.False(t, r.Interrupted)
		assert.Equal(t, 1, r.JudgeCalls)
	}
}

func TestCancelWhileWaitingForTheJudge(t *testing.T) {
	c := judged(t, `run: {command: [cat]}
concurrency: 2
judge:
  concurrency: 1
  command: [sleep, '30']`, "a", "b")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	waiting, judging := 0, 0

	report, err := c.Execute(ctx, Options{Collect: true, OnEvent: func(e Event) error {
		switch e.Phase {
		case PhaseJudgeWait:
			waiting++
		case PhaseJudge:
			judging++
		}
		// One attempt has the judge. The other one waits for it.
		if waiting == 2 && judging == 1 {
			cancel()
		}
		return nil
	}})

	require.ErrorIs(t, err, context.Canceled)
	require.Len(t, report.Results, 2)
	queued := 0
	for _, r := range report.Results {
		assert.True(t, r.Interrupted)
		if _, judged := r.Timings[PhaseJudge]; judged {
			continue
		}
		queued++
		assert.Zero(t, r.JudgeCalls)
		require.NotEmpty(t, r.Problems)
		assert.Equal(t, Problem{Phase: PhaseJudgeWait, Kind: "canceled", Message: "context canceled"}, r.Problems[0])
	}
	assert.Equal(t, 1, queued)
}

func TestFailedJudgeReleasesItsTurn(t *testing.T) {
	c := judged(t, `run: {command: [cat]}
concurrency: 3
judge:
  concurrency: 1
  command: [false]`, "a", "b", "c")
	// A turn that is never released would block the other attempts forever.
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	report, err := c.Execute(ctx, Options{})

	require.NoError(t, err)
	assert.Equal(t, 3, report.Summary.Errors)
	assert.Equal(t, 3, report.Summary.JudgeCalls)
}
