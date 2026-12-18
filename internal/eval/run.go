package eval

import (
	"context"
	"errors"
	"fmt"
	"time"

	"essai/internal/workspace"
)

type Result struct {
	Evidence

	Scenario   string  `json:"scenario"`
	Attempt    int     `json:"attempt"`
	DurationMS int64   `json:"duration_ms"`
	Checks     []Check `json:"checks,omitempty"`
	Status     string  `json:"status"`
	Error      string  `json:"error,omitempty"`
}

type Summary struct {
	Runs           int      `json:"runs"`
	Passed         int      `json:"passed"`
	Errors         int      `json:"errors"`
	Checks         int      `json:"checks"`
	ChecksPassed   int      `json:"checks_passed"`
	Criteria       int      `json:"criteria"`
	CriteriaPassed int      `json:"criteria_passed"`
	ReportedCost   *float64 `json:"reported_cost,omitempty"`
	MeanToolF1     *float64 `json:"mean_tool_f1,omitempty"`
	InputTokens    int64    `json:"input_tokens"`
	OutputTokens   int64    `json:"output_tokens"`
	K              int      `json:"k"`
	PassAtK        float64  `json:"pass_at_k"`
	PassAllK       float64  `json:"pass_all_k"`
}

type Report struct {
	Results []Result `json:"results"`
	Summary Summary  `json:"summary"`
}

func (c *Campaign) Run(ctx context.Context, onResult func(Result)) Report {
	var report Report
scenarios:
	for _, s := range c.Scenarios {
		for i := range c.Repeat {
			if ctx.Err() != nil {
				break scenarios
			}
			r := c.runOne(ctx, s, i+1)
			report.Results = append(report.Results, r)
			if onResult != nil {
				onResult(r)
			}
		}
	}
	report.Summary = summarize(c.Repeat, report.Results)
	return report
}

func (c *Campaign) runOne(ctx context.Context, scenario Scenario, attempt int) Result {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	r := Result{Scenario: scenario.Name, Attempt: attempt, Status: "pass"}
	r.Input = scenario.Input
	r.Args = scenario.Args
	err := workspace.With(ctx, scenario.Fixture, func(w workspace.Workspace) (err error) {
		defer func() { err = errors.Join(err, c.teardown(ctx, w)) }()
		for i, command := range c.Setup {
			if _, err := w.Exec(ctx, w.Expand(command), ""); err != nil {
				return fmt.Errorf("setup step %d: %w", i+1, err)
			}
		}
		runner := c.Runner
		runner.Command = w.Expand(runner.Command)
		r.Answer, err = runner.Run(ctx, w.Exec, r.Input, r.Args...)
		if err != nil {
			return fmt.Errorf("run: %w", err)
		}
		g := grader{exec: w.WithPrefix(c.CheckPrefix), evidence: r.Evidence, judge: c.Judge}
		r.Checks = g.score(ctx, scenario.Expect)
		return ctx.Err()
	})
	r.DurationMS = time.Since(start).Milliseconds()
	for _, check := range r.Checks {
		if check.Error != "" {
			r.Status = "error"
			break
		}
		if !check.Passed {
			r.Status = "fail"
		}
	}
	if err != nil {
		r.Status = "error"
		r.Error = err.Error()
	}
	return r
}

func (c *Campaign) teardown(ctx context.Context, w workspace.Workspace) error {
	if len(c.Teardown) == 0 {
		return nil
	}
	// Cleanup must still run after a timeout or interrupt.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	var failures error
	for i, command := range c.Teardown {
		if _, err := w.Exec(cleanup, w.Expand(command), ""); err != nil {
			failures = errors.Join(failures, fmt.Errorf("teardown step %d: %w", i+1, err))
		}
	}
	return failures
}

func summarize(k int, results []Result) Summary {
	s := Summary{Runs: len(results), K: k}
	if len(results) == 0 {
		return s
	}
	passes := map[string]int{}
	var toolCount int
	var toolSum float64
	for _, r := range results {
		count := passes[r.Scenario]
		switch r.Status {
		case "pass":
			s.Passed++
			count++
		case "error":
			s.Errors++
		}
		passes[r.Scenario] = count
		s.InputTokens += r.InputTokens
		s.OutputTokens += r.OutputTokens
		if r.Cost != nil {
			if s.ReportedCost == nil {
				s.ReportedCost = new(float64)
			}
			*s.ReportedCost += *r.Cost
		}
		for _, c := range r.Checks {
			if c.Error != "" {
				continue
			}
			if c.F1 != nil {
				toolCount++
				toolSum += *c.F1
			}
			s.Checks++
			if c.Passed {
				s.ChecksPassed++
			}
			if c.Kind == "criteria" {
				s.Criteria++
				if c.Passed {
					s.CriteriaPassed++
				}
			}
		}
	}
	if toolCount > 0 {
		mean := toolSum / float64(toolCount)
		s.MeanToolF1 = &mean
	}
	for _, count := range passes {
		if count > 0 {
			s.PassAtK++
		}
		if count == k {
			s.PassAllK++
		}
	}
	s.PassAtK /= float64(len(passes))
	s.PassAllK /= float64(len(passes))
	return s
}
