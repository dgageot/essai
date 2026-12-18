package eval

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"essai/internal/agent"
	"essai/internal/sandbox"
)

type Result struct {
	Agent      string `json:"agent"`
	Scenario   string `json:"scenario"`
	Attempt    int    `json:"attempt"`
	DurationMS int64  `json:"duration_ms"`
	Evidence
	Checks []Check `json:"checks,omitempty"`
	Status string  `json:"status"`
	Error  string  `json:"error,omitempty"`
}

type Summary struct {
	Agent           string   `json:"agent"`
	Runs            int      `json:"runs"`
	Passed          int      `json:"passed"`
	Errors          int      `json:"errors"`
	SafetyFailures  int      `json:"safety_failures"`
	Checks          int      `json:"checks"`
	ChecksPassed    int      `json:"checks_passed"`
	Relevance       int      `json:"relevance"`
	RelevancePassed int      `json:"relevance_passed"`
	ReportedCost    *float64 `json:"reported_cost,omitempty"`
	MeanToolF1      *float64 `json:"mean_tool_f1,omitempty"`
	InputTokens     int64    `json:"input_tokens"`
	OutputTokens    int64    `json:"output_tokens"`
	K               int      `json:"k"`
	PassAtK         float64  `json:"pass_at_k"`
	PassAllK        float64  `json:"pass_all_k"`
}

type Report struct {
	Results   []Result  `json:"results"`
	Summaries []Summary `json:"summaries"`
}

func (c *Config) Run(ctx context.Context, onResult func(Result)) Report {
	var report Report
	for _, name := range slices.Sorted(maps.Keys(c.Agents)) {
		a := c.Agents[name]
		box := a.Environment(c.Sandbox)
		start := len(report.Results)
		for _, s := range c.Scenarios {
			for i := range c.Repeat {
				if ctx.Err() != nil {
					return report
				}
				r := c.runOne(ctx, box, name, a, s, i+1)
				report.Results = append(report.Results, r)
				if onResult != nil {
					onResult(r)
				}
			}
		}
		report.Summaries = append(report.Summaries, summarize(name, c.Repeat, report.Results[start:]))
	}
	return report
}

func (c *Config) runOne(ctx context.Context, box sandbox.Config, name string, a agent.Agent, scenario Scenario, attempt int) Result {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	r := Result{Agent: name, Scenario: scenario.Name, Attempt: attempt, Status: "pass"}
	r.Input = scenario.Input
	err := box.Run(ctx, scenario.Fixture, func(exec sandbox.Exec) error {
		answer, err := a.Run(ctx, exec, r.Input)
		if err != nil {
			return fmt.Errorf("agent: %w", err)
		}
		r.Answer = answer
		g := grader{exec: exec, evidence: r.Evidence}
		if c.Judge != nil {
			g.judge = c.Judge
			g.judgeBox = c.Judge.Environment(c.Sandbox)
		}
		r.Checks = g.score(ctx, scenario.Expect, false)
		r.Checks = append(r.Checks, g.score(ctx, scenario.Safety, true)...)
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

func summarize(name string, k int, results []Result) Summary {
	s := Summary{Agent: name, Runs: len(results), K: k}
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
			} else if c.Safety {
				s.SafetyFailures++
			}
			if c.Kind == "relevance" {
				s.Relevance++
				if c.Passed {
					s.RelevancePassed++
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
