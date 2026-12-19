package cli

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"essai/internal/eval"
)

// printer writes the text report. It keeps the first write error,
// so that callers check for errors once, at the end.
type printer struct {
	terminal

	w   io.Writer
	err error
}

func (p *printer) printf(format string, args ...any) {
	if p.err == nil {
		_, p.err = fmt.Fprintf(p.w, format, args...)
	}
}

// result prints one attempt, and the checks that did not pass.
func (p *printer) result(r eval.Result) {
	p.printf("%s %s #%d (%dms)\n", p.label(r.Status, fmt.Sprintf("%-5s", strings.ToUpper(string(r.Status)))), r.Scenario, r.Attempt, r.DurationMS)

	if r.Error != "" {
		p.printf("  %s\n", r.Error)
	}

	for _, check := range r.Checks {
		if check.Passed {
			continue
		}

		p.printf("  ")
		p.check(check)
	}
}

func (p *printer) check(check eval.Check) {
	p.printf("%s %q", check.Kind, check.Name)
	if detail := cmp.Or(check.Error, check.Reason); detail != "" {
		p.printf(": %s", detail)
	}
	p.printf("\n")
}

func (p *printer) summary(s eval.Summary) {
	if s.Reused > 0 {
		p.printf("Reused %d saved attempts\n", s.Reused)
	}

	if !s.Complete {
		p.printf("%s: %d/%d started, %d interrupted, %d not started\n", p.label(eval.StatusError, "INCOMPLETE"), s.Runs, s.Planned, s.Interrupted, s.NotStarted)
	}

	p.printf("%d/%d %s, %d %s, %d %s, %d/%d checks", s.Passed, s.Runs, p.countLabel(eval.StatusPass, s.Passed, "passed"),
		s.Failed, p.countLabel(eval.StatusFail, s.Failed, "failed"), s.Errors, p.countLabel(eval.StatusError, s.Errors, "errors"), s.ChecksPassed, s.Checks)

	if s.MeanToolF1 != nil {
		p.printf(", tool F1 %.1f%%", *s.MeanToolF1*100)
	}

	if s.Criteria > 0 {
		p.printf(", criteria %d/%d", s.CriteriaPassed, s.Criteria)
	}
	p.printf("\n")

	if s.K > 1 && s.Complete {
		p.printf("Reliability: pass@%d %.1f%%, pass^%d %.1f%%, %d flaky, %d inconclusive\n", s.K, s.PassAtK*100, s.K, s.PassAllK*100, s.Flaky, s.Inconclusive)
	}

	p.agreement(s)
	p.printf("Time: %s wall, %dms median, %dms p95, %.1f attempts/min\n", time.Duration(s.WallMS)*time.Millisecond, s.MedianMS, s.P95MS, s.PerMinute)

	if s.InputTokens+s.OutputTokens > 0 || s.JudgeCalls > 0 || s.TotalCost != nil {
		p.printf("Usage: agent %d in/%d out, judge %d calls (%d in/%d out)", s.InputTokens, s.OutputTokens, s.JudgeCalls, s.JudgeUsage.InputTokens, s.JudgeUsage.OutputTokens)

		if s.ReportedCost != nil {
			p.printf(", agent $%.6f", *s.ReportedCost)
		}

		if s.JudgeUsage.Cost != nil {
			p.printf(", judge $%.6f", *s.JudgeUsage.Cost)
		}

		if s.TotalCost != nil {
			p.printf(", reported cost $%.6f", *s.TotalCost)
		}
		p.printf("\n")
	}

	for _, item := range s.Scenarios {
		for _, criterion := range slices.Sorted(maps.Keys(item.Disagreements)) {
			p.printf("  %s: judge split %dx on %q\n", item.Name, item.Disagreements[criterion], criterion)
		}

		if item.Status == eval.ScenarioPassed || item.Runs == 0 {
			continue
		}

		p.printf("  %s: %s (%d/%d passed)\n", item.Name, item.Status, item.Passed, item.Runs)
		for _, name := range slices.Sorted(maps.Keys(item.Failures)) {
			p.printf("    %dx %s\n", item.Failures[name], name)
		}
	}

	for _, group := range slices.Sorted(maps.Keys(s.ErrorGroups)) {
		p.printf("  %s: %d errors\n", group, s.ErrorGroups[group])
	}
}

func (p *printer) agreement(s eval.Summary) {
	total := s.JudgeUnanimous + s.JudgeSplit
	if total == 0 && s.JudgeInconclusive == 0 {
		return
	}

	rate := "n/a"
	if total > 0 {
		rate = fmt.Sprintf("%.1f%%", 100*float64(s.JudgeUnanimous)/float64(total))
	}

	p.printf("Judge agreement: %s (%d unanimous, %d split, %d inconclusive)\n", rate, s.JudgeUnanimous, s.JudgeSplit, s.JudgeInconclusive)
}
