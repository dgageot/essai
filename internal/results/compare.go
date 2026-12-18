package results

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"

	"essai/internal/eval"
)

type metrics struct {
	attempts, passed, consistent int
	durations                    []int64
	cost                         float64
	costKnown                    int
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
	var summary eval.Summary
	if err := readJSON(s.Dir, "summary.json", &summary); err != nil {
		return nil, err
	}
	if s.meta.Status != "completed" || !summary.Complete {
		return nil, fmt.Errorf("incomplete run %s: resume it before comparing", s.Dir)
	}
	counts := make(map[string]int)
	for _, scenario := range summary.Scenarios {
		if scenario.Errors == 0 {
			counts[scenario.Name] = scenario.Passed
		} else {
			counts[scenario.Name] = -1
		}
	}
	return counts, nil
}

// Compare pairs only identical scenario definitions, fixtures and repeat counts.
func Compare(ctx context.Context, out io.Writer, left, right string) error {
	a, err := Open(left)
	if err != nil {
		return err
	}
	b, err := Open(right)
	if err != nil {
		return err
	}
	if a.meta.Repeat != b.meta.Repeat {
		return errors.New("cannot compare different repeat counts")
	}
	x, err := a.counts()
	if err != nil {
		return err
	}
	y, err := b.counts()
	if err != nil {
		return err
	}
	all := maps.Clone(a.meta.Scenarios)
	maps.Copy(all, b.meta.Scenarios)
	matched := make(map[string]bool)
	var improved, regressed, unchanged int
	if _, err := fmt.Fprintf(out, "Baseline: %s\nCandidate: %s\n", a.meta.ID, b.meta.ID); err != nil {
		return err
	}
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
				improved++
				detail = fmt.Sprintf("improved %d -> %d passes", x[name], y[name])
			case x[name] > y[name]:
				regressed++
				detail = fmt.Sprintf("regressed %d -> %d passes", x[name], y[name])
			default:
				unchanged++
				continue
			}
		}
		if _, err := fmt.Fprintf(out, "  %s: %s\n", name, detail); err != nil {
			return err
		}
	}
	if len(matched) == 0 {
		return errors.New("no matching, fully evaluated scenarios")
	}
	m, err := a.metrics(ctx, matched)
	if err != nil {
		return err
	}
	n, err := b.metrics(ctx, matched)
	if err != nil {
		return err
	}
	if m.attempts != len(matched)*a.meta.Repeat || n.attempts != m.attempts || m.attempts == 0 {
		return errors.New("incomplete results log")
	}
	for name := range matched {
		if x[name] == a.meta.Repeat {
			m.consistent++
		}
		if y[name] == b.meta.Repeat {
			n.consistent++
		}
	}
	rate := func(count int) float64 { return 100 * float64(count) / float64(m.attempts) }
	cost := "unavailable (missing usage)"
	if m.costKnown == m.attempts && n.costKnown == n.attempts {
		cost = fmt.Sprintf("$%.6f -> $%.6f (%+.6f)", m.cost, n.cost, n.cost-m.cost)
	}
	_, err = fmt.Fprintf(out, "%d matched, %d improved, %d regressed, %d unchanged\nPass rate: %.1f%% -> %.1f%% (%+.1f pp)\nPassed every time: %d -> %d of %d\nMedian: %dms -> %dms\nReported cost: %s\n", len(matched), improved, regressed, unchanged, rate(m.passed), rate(n.passed), rate(n.passed-m.passed), m.consistent, n.consistent, len(matched), m.median(), n.median(), cost)
	return err
}
