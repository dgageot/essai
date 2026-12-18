package eval

import (
	"context"
	"errors"
	"fmt"
	"time"

	"essai/internal/agent"
	"essai/internal/workspace"
)

// teardownTimeout bounds cleanup, which runs even after the attempt timed out.
const teardownTimeout = time.Minute

// Status is the outcome of one attempt.
type Status string

// Outcomes of an attempt. An error means that the attempt or one of its checks
// could not run. It says nothing about the agent's answer.
const (
	StatusPass  Status = "pass"
	StatusFail  Status = "fail"
	StatusError Status = "error"
)

// Result describes one attempt at a scenario.
type Result struct {
	Evidence

	Scenario   string  `json:"scenario"`
	Attempt    int     `json:"attempt"`
	DurationMS int64   `json:"duration_ms"`
	Checks     []Check `json:"checks,omitempty"`
	Status     Status  `json:"status"`
	Error      string  `json:"error,omitempty"`
}

// Report holds every result of a campaign and their summary.
type Report struct {
	Results []Result `json:"results"`
	Summary Summary  `json:"summary"`
}

// Run attempts every scenario, in order, and calls onResult after each attempt.
// When ctx is done, it stops and reports the attempts made so far.
func (c *Campaign) Run(ctx context.Context, onResult func(Result)) Report {
	results := c.attempts(ctx, onResult)
	return Report{Results: results, Summary: summarize(c.Repeat, results)}
}

func (c *Campaign) attempts(ctx context.Context, onResult func(Result)) []Result {
	var results []Result
	for _, scenario := range c.Scenarios {
		for n := 1; n <= c.Repeat; n++ {
			if ctx.Err() != nil {
				return results
			}
			r := c.attempt(ctx, scenario, n)
			results = append(results, r)
			if onResult != nil {
				onResult(r)
			}
		}
	}
	return results
}

// attempt runs a scenario once, in a fresh copy of its fixture, within the timeout.
func (c *Campaign) attempt(ctx context.Context, scenario Scenario, n int) Result {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()

	r := Result{
		Evidence: Evidence{Input: scenario.Input, Args: scenario.Args},
		Scenario: scenario.Name,
		Attempt:  n,
	}
	err := workspace.With(ctx, func(w workspace.Workspace) error {
		// The copy comes before setup. If it fails, there is nothing to tear down.
		if err := scenario.Fixture.copyTo(w.Dir); err != nil {
			return err
		}
		return c.evaluate(ctx, w, scenario.Expect, &r)
	})
	r.DurationMS = time.Since(start).Milliseconds()
	r.Status = status(r.Checks, err)
	if err != nil {
		r.Error = err.Error()
	}
	return r
}

// evaluate runs setup, the agent, and the checks, and records the evidence in r.
// Teardown runs in every case, so that a failed attempt leaves nothing behind.
func (c *Campaign) evaluate(ctx context.Context, w workspace.Workspace, expect Expectations, r *Result) (err error) {
	defer func() { err = errors.Join(err, c.teardown(ctx, w)) }()

	if err := c.setup(ctx, w); err != nil {
		return err
	}
	if r.Answer, err = runAgent(ctx, w, c.Runner, r.Input, r.Args...); err != nil {
		return fmt.Errorf("run: %w", err)
	}
	g := grader{exec: w.WithPrefix(c.CheckPrefix), judge: c.Judge, evidence: r.Evidence}
	r.Checks = g.score(ctx, expect)
	return ctx.Err()
}

// setup stops at the first step that fails.
func (c *Campaign) setup(ctx context.Context, w workspace.Workspace) error {
	for i, command := range c.Setup {
		if _, err := w.Exec(ctx, w.Expand(command), ""); err != nil {
			return fmt.Errorf("setup step %d: %w", i+1, err)
		}
	}
	return nil
}

// teardown runs every step, even after a failure, a timeout, or an interrupt.
func (c *Campaign) teardown(ctx context.Context, w workspace.Workspace) error {
	if len(c.Teardown) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), teardownTimeout)
	defer cancel()

	var failures error
	for i, command := range c.Teardown {
		if _, err := w.Exec(ctx, w.Expand(command), ""); err != nil {
			failures = errors.Join(failures, fmt.Errorf("teardown step %d: %w", i+1, err))
		}
	}
	return failures
}

// runAgent runs an agent command in a workspace.
func runAgent(ctx context.Context, w workspace.Workspace, a agent.Config, input string, args ...string) (agent.Answer, error) {
	a.Command = w.Expand(a.Command)
	return a.Run(ctx, w.Exec, input, args...)
}

func status(checks []Check, err error) Status {
	if err != nil {
		return StatusError
	}
	result := StatusPass
	for _, check := range checks {
		if check.Error != "" {
			return StatusError
		}
		if !check.Passed {
			result = StatusFail
		}
	}
	return result
}
