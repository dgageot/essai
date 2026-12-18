package eval

// Summary aggregates the results of a campaign.
type Summary struct {
	Runs   int `json:"runs"`
	Passed int `json:"passed"`
	Errors int `json:"errors"`

	// Checks that could not run are not counted.
	Checks         int `json:"checks"`
	ChecksPassed   int `json:"checks_passed"`
	Criteria       int `json:"criteria"`
	CriteriaPassed int `json:"criteria_passed"`

	// ReportedCost and MeanToolF1 are nil when no attempt provides them.
	ReportedCost *float64 `json:"reported_cost,omitempty"`
	MeanToolF1   *float64 `json:"mean_tool_f1,omitempty"`
	InputTokens  int64    `json:"input_tokens"`
	OutputTokens int64    `json:"output_tokens"`

	// K is the number of attempts per scenario. PassAtK is the share of
	// scenarios that passed at least once, PassAllK the share that passed every time.
	K        int     `json:"k"`
	PassAtK  float64 `json:"pass_at_k"`
	PassAllK float64 `json:"pass_all_k"`
}

func summarize(k int, results []Result) Summary {
	s := Summary{Runs: len(results), K: k}
	if len(results) == 0 {
		return s
	}
	var f1Sum float64
	var f1Count int
	for _, r := range results {
		switch r.Status {
		case StatusPass:
			s.Passed++
		case StatusError:
			s.Errors++
		}
		s.InputTokens += r.InputTokens
		s.OutputTokens += r.OutputTokens
		if r.Cost != nil {
			if s.ReportedCost == nil {
				s.ReportedCost = new(float64)
			}
			*s.ReportedCost += *r.Cost
		}
		for _, check := range r.Checks {
			if check.Error != "" {
				continue
			}
			s.Checks++
			if check.Passed {
				s.ChecksPassed++
			}
			if check.Kind == kindCriteria {
				s.Criteria++
				if check.Passed {
					s.CriteriaPassed++
				}
			}
			if check.F1 != nil {
				f1Sum += *check.F1
				f1Count++
			}
		}
	}
	if f1Count > 0 {
		mean := f1Sum / float64(f1Count)
		s.MeanToolF1 = &mean
	}
	s.PassAtK, s.PassAllK = passRates(k, results)
	return s
}

// passRates returns the share of scenarios that passed at least once, and the
// share that passed all k attempts. Results must not be empty.
func passRates(k int, results []Result) (atLeastOnce, everyTime float64) {
	passes := map[string]int{}
	for _, r := range results {
		// Scenarios that never pass must be in the map too.
		n := passes[r.Scenario]
		if r.Status == StatusPass {
			n++
		}
		passes[r.Scenario] = n
	}
	for _, n := range passes {
		if n > 0 {
			atLeastOnce++
		}
		if n == k {
			everyTime++
		}
	}
	scenarios := float64(len(passes))
	return atLeastOnce / scenarios, everyTime / scenarios
}
