package results

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"essai/internal/eval"
)

type metrics struct {
	attempts, passed, anyPass, consistent int
	durations                             []int64
	cost                                  float64
	costKnown                             int
}

func (s *Store) metrics(ctx context.Context, matched map[string]bool) (metrics, error) {
	var m metrics

	err := s.Replay(ctx, false, func(r eval.Result) error {
		if !matched[r.Scenario] {
			return nil
		}

		m.attempts++

		if r.Status == eval.StatusPass {
			m.passed++
		}

		m.durations = append(m.durations, r.DurationMS)

		if r.Cost != nil && (r.JudgeCalls == 0 || r.JudgeUsage.Cost != nil) {
			m.costKnown++
			m.cost += *r.Cost

			if r.JudgeUsage.Cost != nil {
				m.cost += *r.JudgeUsage.Cost
			}
		}

		return nil
	})

	slices.Sort(m.durations)
	return m, err
}

func (m metrics) median() int64 {
	n := len(m.durations)
	return (m.durations[n/2] + m.durations[(n-1)/2]) / 2
}

func (s *Store) counts() (map[string]int, error) {
	if s.meta.Status != "completed" {
		return nil, fmt.Errorf("incomplete run %s: resume it before comparing", s.Dir)
	}

	summary, err := s.Summary()
	if err != nil {
		return nil, err
	}

	if !summary.Complete || len(summary.Scenarios) != len(s.meta.Scenarios) {
		return nil, errors.New("incomplete run summary")
	}

	counts := make(map[string]int)

	for _, scenario := range summary.Scenarios {
		_, duplicate := counts[scenario.Name]
		if duplicate || s.meta.Scenarios[scenario.Name] == "" || scenario.Runs != s.meta.Repeat {
			return nil, errors.New("invalid scenario summary")
		}

		if scenario.Errors == 0 {
			counts[scenario.Name] = scenario.Passed
		} else {
			counts[scenario.Name] = -1
		}
	}

	return counts, nil
}

// Comparison covers only matched scenarios, but records why others were skipped.
type Comparison struct {
	Baseline, Candidate                     string
	Matched, Improved, Regressed, Unchanged int
	Details                                 []string
	Metrics                                 [][4]string
	Delta                                   float64 // Candidate minus baseline pass rate, as a fraction.
	PValue                                  float64
}

// Compare pairs only identical scenario definitions, fixtures and repeat counts.
func Compare(ctx context.Context, left, right string) (*Comparison, error) {
	a, err := Open(left)
	if err != nil {
		return nil, err
	}

	b, err := Open(right)
	if err != nil {
		return nil, err
	}

	if a.meta.Repeat != b.meta.Repeat {
		return nil, errors.New("cannot compare different repeat counts")
	}

	x, err := a.counts()
	if err != nil {
		return nil, err
	}

	y, err := b.counts()
	if err != nil {
		return nil, err
	}

	all := maps.Clone(a.meta.Scenarios)
	maps.Copy(all, b.meta.Scenarios)
	matched := make(map[string]bool)
	c := &Comparison{Baseline: a.meta.ID, Candidate: b.meta.ID}

	for _, name := range slices.Sorted(maps.Keys(all)) {
		var detail string
		switch {
		case a.meta.Scenarios[name] == "":
			detail = "only in candidate"
		case b.meta.Scenarios[name] == "":
			detail = "only in baseline"
		case a.meta.Scenarios[name] != b.meta.Scenarios[name]:
			detail = "changed definition or fixture"
		case x[name] < 0 || y[name] < 0:
			detail = "inconclusive (execution errors)"
		default:
			matched[name] = true

			switch {
			case x[name] < y[name]:
				c.Improved++
				detail = fmt.Sprintf("improved %d -> %d passes", x[name], y[name])
			case x[name] > y[name]:
				c.Regressed++
				detail = fmt.Sprintf("regressed %d -> %d passes", x[name], y[name])
			default:
				c.Unchanged++
				continue
			}
		}

		c.Details = append(c.Details, name+": "+detail)
	}

	if len(matched) == 0 {
		return nil, fmt.Errorf("no matching, fully evaluated scenarios:\n  %s", strings.Join(c.Details, "\n  "))
	}

	m, err := a.metrics(ctx, matched)
	if err != nil {
		return nil, err
	}

	n, err := b.metrics(ctx, matched)
	if err != nil {
		return nil, err
	}

	if m.attempts != len(matched)*a.meta.Repeat || n.attempts != m.attempts || m.attempts == 0 {
		return nil, errors.New("incomplete results log")
	}

	for name := range matched {
		if x[name] > 0 {
			m.anyPass++
		}

		if y[name] > 0 {
			n.anyPass++
		}

		if x[name] == a.meta.Repeat {
			m.consistent++
		}

		if y[name] == b.meta.Repeat {
			n.consistent++
		}
	}

	c.Matched = len(matched)
	c.Delta = float64(n.passed-m.passed) / float64(m.attempts)
	c.PValue = signTest(c.Improved, c.Regressed)

	addRate := func(label string, baseline, candidate, total int) {
		pct := func(count int) float64 { return 100 * float64(count) / float64(total) }
		c.Metrics = append(c.Metrics, [4]string{label, fmt.Sprintf("%.1f%%", pct(baseline)), fmt.Sprintf("%.1f%%", pct(candidate)), fmt.Sprintf("%+.1f pp", pct(candidate-baseline))})
	}

	addRate("Pass rate", m.passed, n.passed, m.attempts)
	if k := a.meta.Repeat; k > 1 {
		addRate(fmt.Sprintf("pass@%d", k), m.anyPass, n.anyPass, c.Matched)
		addRate(fmt.Sprintf("pass^%d", k), m.consistent, n.consistent, c.Matched)
	}

	c.Metrics = append(c.Metrics, [4]string{"Median latency", fmt.Sprintf("%dms", m.median()), fmt.Sprintf("%dms", n.median()), fmt.Sprintf("%+dms", n.median()-m.median())})

	cost := [4]string{"Reported cost", "n/a", "n/a", "n/a"}
	if m.costKnown == m.attempts && n.costKnown == n.attempts {
		cost = [4]string{"Reported cost", fmt.Sprintf("$%.6f", m.cost), fmt.Sprintf("$%.6f", n.cost), fmt.Sprintf("%+.6f", n.cost-m.cost)}
	}

	c.Metrics = append(c.Metrics, cost)

	return c, nil
}

// signTest is the exact two-sided paired sign test. Each changed scenario
// casts one vote, even with repeats. Under the null each direction is equally
// likely. Sum the smaller binomial tail from its largest term to avoid losing
// precision or overflowing a binomial coefficient.
func signTest(up, down int) float64 {
	n, k := up+down, min(up, down)
	if k == n/2 {
		return 1
	}

	logFactorial := func(x int) float64 {
		v, _ := math.Lgamma(float64(x) + 1)
		return v
	}

	term := math.Exp(logFactorial(n) - logFactorial(k) - logFactorial(n-k) - float64(n)*math.Ln2)
	tail := term

	for i := k; i > 0; i-- {
		term *= float64(i) / float64(n-i+1)
		tail += term
	}

	return min(1, 2*tail)
}
