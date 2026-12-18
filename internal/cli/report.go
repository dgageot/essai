package cli

import (
	"cmp"
	"fmt"
	"io"
	"strings"

	"essai/internal/eval"
)

type printer struct {
	w   io.Writer
	err error
}

func (p *printer) printf(format string, args ...any) {
	if p.err == nil {
		_, p.err = fmt.Fprintf(p.w, format, args...)
	}
}

func printResult(out *printer, r eval.Result) {
	out.printf("%-5s %s #%d (%dms)\n", strings.ToUpper(r.Status), r.Scenario, r.Attempt, r.DurationMS)
	if r.Error != "" {
		out.printf("  %s\n", r.Error)
	}
	for _, c := range r.Checks {
		if c.Passed {
			continue
		}
		out.printf("  %s %q", c.Kind, c.Name)
		if detail := cmp.Or(c.Error, c.Reason); detail != "" {
			out.printf(": %s", detail)
		}
		out.printf("\n")
	}
}

func printSummary(out *printer, s eval.Summary) {
	out.printf("%d/%d passed, %d errors, %d/%d checks", s.Passed, s.Runs, s.Errors, s.ChecksPassed, s.Checks)
	if s.MeanToolF1 != nil {
		out.printf(", tool F1 %.1f%%", *s.MeanToolF1*100)
	}
	if s.Criteria > 0 {
		out.printf(", criteria %d/%d", s.CriteriaPassed, s.Criteria)
	}
	if s.ReportedCost != nil {
		out.printf(", reported cost $%.6f", *s.ReportedCost)
	}
	if s.K > 1 {
		out.printf(", pass@%d %.1f%%, pass^%d %.1f%%", s.K, s.PassAtK*100, s.K, s.PassAllK*100)
	}
	out.printf("\n")
}
