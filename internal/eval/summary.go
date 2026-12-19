package eval

import (
	"slices"
	"time"
)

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
		s.MeanToolF1 = new(a.f1Sum / float64(a.f1Count))
	}

	for i := range s.Scenarios {
		item := &s.Scenarios[i]

		switch {
		case item.Interrupted > 0 || item.Runs < s.K:
			item.Status = ScenarioInterrupted
		case item.Errors > 0:
			item.Status = ScenarioInconclusive
			s.Inconclusive++
		case item.Passed == s.K:
			item.Status = ScenarioPassed
		case item.Passed == 0:
			item.Status = ScenarioFailed
		default:
			item.Status = ScenarioFlaky
			s.Flaky++
		}

		if item.Passed > 0 && item.Status != ScenarioInterrupted {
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
