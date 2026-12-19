package eval

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"essai/internal/workspace"
)

func campaignForTest(t *testing.T, config string, names ...string) *Campaign {
	t.Helper()
	return campaignWithExpect(t, config, "equals: hi", names...)
}

func judged(t *testing.T, config string, names ...string) *Campaign {
	t.Helper()
	return campaignWithExpect(t, config, "criteria: [polite]", names...)
}

func campaignWithExpect(t *testing.T, config, expect string, names ...string) *Campaign {
	t.Helper()
	files := fstest.MapFS{"campaign.yaml": file("scenarios: [scenario-*.yaml]\n" + config)}
	for _, name := range names {
		files["scenario-"+name+".yaml"] = file("name: " + name + "\ninput: hi\nexpect: {" + expect + "}")
	}
	c, err := LoadFS(files, "campaign.yaml")
	require.NoError(t, err)
	return c
}

func fakeExec(ctx context.Context, command []string, stdin string, _ ...string) (string, error) {
	switch command[0] {
	case "cat":
		return stdin, nil
	case "echo":
		return command[1], nil
	case "false":
		return "", errors.New("exit status 1")
	case "wait":
		<-ctx.Done()
		return "", ctx.Err()
	default:
		return "", errors.New("unexpected command: " + command[0])
	}
}

func judgeAfter(delay time.Duration, answer string) workspace.Exec {
	return func(ctx context.Context, command []string, stdin string, env ...string) (string, error) {
		if command[0] != "judge" {
			return fakeExec(ctx, command, stdin, env...)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(delay):
			return answer, nil
		}
	}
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
	log := filepath.Join(t.TempDir(), "log")
	c := campaignForTest(t, `concurrency: 3
repeat: 4
timeout: 5s
before:
  - [sh, -c, 'echo before >> "$1"', before, '`+log+`']
setup:
  - [touch, ready]
run:
  command: [sh, -c, 'test -f ready && cat']
teardown:
  - [rm, ready]
after:
  - [sh, -c, 'echo after >> "$1"', after, '`+log+`']`, "a", "b", "c")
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

	data, err := os.ReadFile(log)
	require.NoError(t, err)
	assert.Equal(t, "before\nafter\n", string(data))
}

func TestParallelCancelDrainsWorkers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := campaignForTest(t, `concurrency: 3
repeat: 5
run: {command: [wait]}
teardown: [[cleanup, '{name}']]
after: [[after]]`, "a", "b", "c", "d")
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		cleaned := make(chan string, c.Concurrency)
		afterDrained := false
		exec := func(ctx context.Context, command []string, stdin string, env ...string) (string, error) {
			switch command[0] {
			case "cleanup":
				if ctx.Err() == nil {
					cleaned <- command[1]
				}
			case "after":
				afterDrained = ctx.Err() == nil && len(cleaned) == c.Concurrency
			default:
				return fakeExec(ctx, command, stdin, env...)
			}
			return "", ctx.Err()
		}
		var report Report
		var err error

		go func() { report, err = c.Execute(ctx, Options{Exec: exec}) }()
		synctest.Wait()
		cancel()
		synctest.Wait()

		require.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, 3, report.Summary.Interrupted)
		assert.Equal(t, 17, report.Summary.NotStarted)
		assert.False(t, report.Summary.Complete)
		assert.Zero(t, report.Summary.Flaky)
		close(cleaned)
		names := map[string]bool{}
		for name := range cleaned {
			names[name] = true
		}
		assert.Len(t, names, 3)
		assert.True(t, afterDrained)
	})
}

func TestBeforeFailureStillRunsAfter(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "after")
	c := campaignForTest(t, `before: [[false]]
after: [[touch, '`+marker+`']]
run: {command: [cat]}`, "a")

	report, err := c.Execute(t.Context(), Options{})

	require.ErrorContains(t, err, "before step 1")
	assert.FileExists(t, marker)
	assert.Equal(t, 1, report.Summary.NotStarted)
}

func TestLimits(t *testing.T) {
	for _, tc := range []struct {
		limit, command, reason string
		wallMS                 int64
	}{
		{"errors: 1", "command: [false]", "error limit", 0},
		{"cost: 0.1", `command: [echo, '{"response":"hi","cost":0.12}'], output: json`, "cost limit", 0},
		{"duration: 100ms", "command: [wait]", "deadline exceeded", 100},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c := campaignForTest(t, "limits: {"+tc.limit+"}\nrun: {"+tc.command+"}", "a", "b", "c")

				report, err := c.Execute(t.Context(), Options{Exec: fakeExec})

				require.ErrorContains(t, err, tc.reason)
				assert.Equal(t, tc.wallMS, report.Summary.WallMS)
				assert.False(t, report.Summary.Complete)
				assert.Equal(t, 2, report.Summary.NotStarted)
				assert.Less(t, report.Summary.PassAtK, 1.0)
			})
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
	synctest.Test(t, func(t *testing.T) {
		c := campaignForTest(t, "limits: {rate: 20}\nconcurrency: 3\nrun: {command: [cat]}", "a", "b", "c")
		start := time.Now()

		report, err := c.Execute(t.Context(), Options{Exec: fakeExec, Collect: true})

		require.NoError(t, err)
		require.Len(t, report.Results, 3)
		assert.Equal(t, 3, report.Summary.Passed)
		for i, r := range report.Results {
			assert.Equal(t, time.Duration(i)*50*time.Millisecond, r.Started.Sub(start))
		}
	})
}

func TestLiveRefreshWhileWaitingForAgent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := campaignForTest(t, "run: {command: [wait]}", "a")
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		start := time.Now()
		var refreshes []time.Duration
		opts := Options{Exec: fakeExec, Live: true, OnEvent: func(e Event) error {
			if e.Phase == "" {
				refreshes = append(refreshes, e.Time.Sub(start))
			}

			return nil
		}}
		var err error

		go func() { _, err = c.Execute(ctx, opts) }()
		synctest.Sleep(750 * time.Millisecond)
		cancel()
		synctest.Wait()

		require.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, []time.Duration{250 * time.Millisecond, 500 * time.Millisecond, 750 * time.Millisecond}, refreshes)
	})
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
	synctest.Test(t, func(t *testing.T) {
		c := campaignWithExpect(t, `repeat: 5
concurrency: 5
run:
  command: [echo, '{"response":"hi","cost":0.1}']
  output: json
judge:
  concurrency: 1
  batch: true
  output: json
  command: [judge]`, "criteria: [polite, short]", "case")
		exec := judgeAfter(20*time.Millisecond, `{"response":"{\"verdicts\":[{\"id\":1,\"passed\":true,\"reason\":\"yes\"},{\"id\":2,\"passed\":true,\"reason\":\"yes\"}]}","cost":0.02,"input_tokens":3}`)

		report, err := c.Execute(t.Context(), Options{Exec: exec, Collect: true})

		require.NoError(t, err)
		s := report.Summary
		require.Equal(t, 5, s.Passed, "%+v", report.Results)
		assert.Equal(t, 5, s.JudgeCalls)
		assert.Equal(t, int64(100), s.WallMS)
		assert.Equal(t, 10, s.CriteriaPassed)
		assert.EqualValues(t, 15, s.JudgeUsage.InputTokens)
		require.NotNil(t, s.TotalCost)
		assert.InDelta(t, 0.6, *s.TotalCost, 0.0001)
		for _, r := range report.Results {
			assert.Equal(t, int64(20), r.Timings[PhaseJudge])
		}
	})
}

func TestJudgeWaitDoesNotConsumeTheTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := judged(t, `run: {command: [cat]}
concurrency: 5
timeout: 1s
judge:
  concurrency: 1
  command: [judge]`, "a", "b", "c", "d", "e")
		exec := judgeAfter(300*time.Millisecond, `{"passed":true,"reason":"yes"}`)
		phases := map[Key][]Phase{}

		report, err := c.Execute(t.Context(), Options{Exec: exec, Collect: true, OnEvent: func(e Event) error {
			phases[e.Key] = append(phases[e.Key], e.Phase)
			return nil
		}})

		require.NoError(t, err)
		require.Equal(t, 5, report.Summary.Passed, "%+v", report.Results)

		// The judge takes one attempt at a time, so the last attempt waits for
		// longer than its timeout. Only its own work counts.
		var waits []int64
		for _, r := range report.Results {
			waits = append(waits, r.Timings[PhaseJudgeWait])
		}
		assert.ElementsMatch(t, []int64{0, 300, 600, 900, 1200}, waits)
		for _, steps := range phases {
			assert.Equal(t, []Phase{PhaseFixture, PhaseSetup, PhaseRun, PhaseChecks, PhaseJudgeWait, PhaseJudge, PhaseTeardown, PhaseDone}, steps)
		}
	})
}

func TestTimeoutStillBoundsTheJudge(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := judged(t, `run: {command: [cat]}
concurrency: 2
timeout: 300ms
judge:
  concurrency: 1
  command: [wait]`, "a", "b")

		report, err := c.Execute(t.Context(), Options{Exec: fakeExec, Collect: true})

		require.NoError(t, err)
		require.Equal(t, 2, report.Summary.Errors, "%+v", report.Results)
		for _, r := range report.Results {
			assert.Contains(t, r.Error, "deadline exceeded")
			assert.Equal(t, int64(300), r.Timings[PhaseJudge])
			assert.False(t, r.Interrupted)
			assert.Equal(t, 1, r.JudgeCalls)
		}
	})
}

func TestCancelWhileWaitingForTheJudge(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := judged(t, `run: {command: [cat]}
concurrency: 2
judge:
  concurrency: 1
  command: [wait]`, "a", "b")
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var report Report
		var err error

		go func() { report, err = c.Execute(ctx, Options{Exec: fakeExec, Collect: true}) }()
		synctest.Wait() // One attempt has the judge, the other is queued.
		cancel()
		synctest.Wait()

		require.ErrorIs(t, err, context.Canceled)
		require.Len(t, report.Results, 2)
		assert.Equal(t, 1, report.Summary.JudgeCalls)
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
	})
}

func TestFailedJudgeReleasesItsTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := judged(t, `run: {command: [cat]}
concurrency: 3
judge:
  concurrency: 1
  command: [false]`, "a", "b", "c")

		report, err := c.Execute(t.Context(), Options{Exec: fakeExec})

		require.NoError(t, err)
		assert.Equal(t, 3, report.Summary.Errors)
		assert.Equal(t, 3, report.Summary.JudgeCalls)
	})
}
