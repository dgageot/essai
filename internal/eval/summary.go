package eval

import (
	"slices"
	"time"

	"essai/internal/agent"
)

// ScenarioSummary groups repetitions without treating infrastructure errors as flakiness.
type ScenarioSummary struct {
	Name          string         `json:"name"`
	Status        string         `json:"status"`
	Runs          int            `json:"runs"`
	Passed        int            `json:"passed"`
	Failed        int            `json:"failed"`
	Errors        int            `json:"errors"`
	Interrupted   int            `json:"interrupted"`
	Failures      map[string]int `json:"failures,omitempty"`
	Disagreements map[string]int `json:"judge_disagreements,omitempty"`
}

// Summary aggregates logical attempts. An interrupted run never counts as a pass.
type Summary struct {
	Reused            int               `json:"reused"`
	Planned           int               `json:"planned"`
	Runs              int               `json:"runs"`
	Passed            int               `json:"passed"`
	Failed            int               `json:"failed"`
	Errors            int               `json:"errors"`
	Interrupted       int               `json:"interrupted"`
	NotStarted        int               `json:"not_started"`
	Complete          bool              `json:"complete"`
	StopReason        string            `json:"stop_reason,omitempty"`
	ErrorGroups       map[string]int    `json:"error_groups,omitempty"`
	Scenarios         []ScenarioSummary `json:"scenarios"`
	Flaky             int               `json:"flaky"`
	Inconclusive      int               `json:"inconclusive"`
	Checks            int               `json:"checks"`
	ChecksPassed      int               `json:"checks_passed"`
	Criteria          int               `json:"criteria"`
	CriteriaPassed    int               `json:"criteria_passed"`
	ReportedCost      *float64          `json:"reported_cost,omitempty"`
	TotalCost         *float64          `json:"total_reported_cost,omitempty"`
	MeanToolF1        *float64          `json:"mean_tool_f1,omitempty"`
	InputTokens       int64             `json:"input_tokens"`
	OutputTokens      int64             `json:"output_tokens"`
	JudgeUsage        agent.Usage       `json:"judge_usage"`
	JudgeCalls        int               `json:"judge_calls"`
	JudgeUnanimous    int               `json:"judge_unanimous,omitempty"`
	JudgeSplit        int               `json:"judge_split,omitempty"`
	JudgeInconclusive int               `json:"judge_inconclusive,omitempty"`
	K                 int               `json:"k"`
	PassAtK           float64           `json:"pass_at_k"`
	PassAllK          float64           `json:"pass_all_k"`
	WallMS            int64             `json:"wall_ms"`
	MedianMS          int64             `json:"median_ms"`
	P95MS             int64             `json:"p95_ms"`
	PerMinute         float64           `json:"attempts_per_minute"`
}

// accumulator retains only counts and durations, not prompts, answers or logs.
type accumulator struct {
	s         Summary
	index     map[string]int
	durations []int64
	f1Sum     float64
	f1Count   int
}

func newAccumulator(k int, scenarios []Scenario) *accumulator {
	a := &accumulator{index: make(map[string]int), s: Summary{K: k, ErrorGroups: make(map[string]int)}}

	for _, scenario := range scenarios {
		a.scenario(scenario.Name)
	}

	return a
}

func (a *accumulator) scenario(name string) *ScenarioSummary {
	i, ok := a.index[name]
	if !ok {
		i = len(a.s.Scenarios)
		a.index[name] = i
		a.s.Scenarios = append(a.s.Scenarios, ScenarioSummary{Name: name, Failures: make(map[string]int)})
		a.s.Planned += a.s.K
	}

	return &a.s.Scenarios[i]
}

func addCost(total, cost *float64) *float64 {
	if cost == nil {
		return total
	}

	if total == nil {
		total = new(float64)
	}

	*total += *cost
	return total
}

func (a *accumulator) add(r Result) {
	s := &a.s
	item := a.scenario(r.Scenario)
	s.Runs++
	item.Runs++
	a.durations = append(a.durations, r.DurationMS)

	switch r.Status {
	case StatusPass:
		s.Passed++
		item.Passed++
	case StatusFail:
		s.Failed++
		item.Failed++
	case StatusError:
		s.Errors++
		item.Errors++
	}

	if r.Interrupted {
		s.Interrupted++
		item.Interrupted++
	}

	// One malformed batch may affect multiple checks, but only one attempt.
	groups := make(map[string]bool)

	for _, p := range r.Problems {
		group := string(p.Phase) + "/" + p.Kind
		if !groups[group] {
			s.ErrorGroups[group]++
			groups[group] = true
		}
	}

	s.InputTokens += r.InputTokens
	s.OutputTokens += r.OutputTokens
	s.JudgeUsage.InputTokens += r.JudgeUsage.InputTokens
	s.JudgeUsage.OutputTokens += r.JudgeUsage.OutputTokens
	s.JudgeCalls += r.JudgeCalls

	s.ReportedCost = addCost(s.ReportedCost, r.Cost)
	s.JudgeUsage.Cost = addCost(s.JudgeUsage.Cost, r.JudgeUsage.Cost)
	s.TotalCost = addCost(s.TotalCost, r.Cost)
	s.TotalCost = addCost(s.TotalCost, r.JudgeUsage.Cost)

	for _, check := range r.Checks {
		if len(check.Judgments) > 0 {
			s.recordAgreement(item, check)
		}

		if check.Error != "" {
			continue
		}

		s.Checks++
		if check.Passed {
			s.ChecksPassed++
		} else {
			item.Failures[check.Kind+": "+check.Name]++
		}

		if check.Kind == kindCriteria {
			s.Criteria++
			if check.Passed {
				s.CriteriaPassed++
			}
		}

		if check.F1 != nil {
			a.f1Sum += *check.F1
			a.f1Count++
		}
	}
}

func (s *Summary) recordAgreement(item *ScenarioSummary, check Check) {
	switch {
	case check.Error != "" || len(check.Judgments) < 2:
		s.JudgeInconclusive++
	case slices.ContainsFunc(check.Judgments, func(v Judgment) bool { return v.Passed != check.Passed }):
		s.JudgeSplit++

		if item.Disagreements == nil {
			item.Disagreements = make(map[string]int)
		}

		item.Disagreements[check.Name]++
	default:
		s.JudgeUnanimous++
	}
}

func (a *accumulator) finish(elapsed time.Duration, reason string) Summary {
	s := a.s
	s.StopReason = reason
	s.NotStarted = s.Planned - s.Runs
	s.Complete = reason == "" && s.NotStarted == 0 && s.Interrupted == 0
	s.WallMS = elapsed.Milliseconds()

	if elapsed > 0 {
		s.PerMinute = float64(s.Runs-s.Reused) / elapsed.Minutes()
	}

	if n := len(a.durations); n > 0 {
		slices.Sort(a.durations)
		s.MedianMS = (a.durations[(n-1)/2] + a.durations[n/2]) / 2
		s.P95MS = a.durations[(95*n-1)/100]
	}

	if a.f1Count > 0 {
		mean := a.f1Sum / float64(a.f1Count)
		s.MeanToolF1 = &mean
	}

	for i := range s.Scenarios {
		item := &s.Scenarios[i]

		switch {
		case item.Interrupted > 0 || item.Runs < s.K:
			item.Status = "interrupted"
		case item.Errors > 0:
			item.Status = "inconclusive"
			s.Inconclusive++
		case item.Passed == s.K:
			item.Status = "passed"
		case item.Passed == 0:
			item.Status = "failed"
		default:
			item.Status = "flaky"
			s.Flaky++
		}

		if item.Passed > 0 && item.Status != "interrupted" {
			s.PassAtK++
		}

		if item.Passed == s.K {
			s.PassAllK++
		}
	}

	// Use the full plan, not just scenarios that happened to start.
	if n := len(s.Scenarios); n > 0 {
		s.PassAtK /= float64(n)
		s.PassAllK /= float64(n)
	}

	return s
}
