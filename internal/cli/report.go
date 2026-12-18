package cli

import (
	"cmp"
	"fmt"
	"io"
	"strings"

	"essai/internal/eval"
)

// printer writes the text report. It keeps the first write error,
// so that callers check for errors once, at the end.
type printer struct {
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
	p.printf("%-5s %s #%d (%dms)\n", strings.ToUpper(string(r.Status)), r.Scenario, r.Attempt, r.DurationMS)
	if r.Error != "" {
		p.printf("  %s\n", r.Error)
	}
	for _, check := range r.Checks {
		if check.Passed {
			continue
		}
		p.printf("  %s %q", check.Kind, check.Name)
		if detail := cmp.Or(check.Error, check.Reason); detail != "" {
			p.printf(": %s", detail)
		}
		p.printf("\n")
	}
}

// summary prints the totals on one line. It omits the metrics that do not apply.
func (p *printer) summary(s eval.Summary) {
	p.printf("%d/%d passed, %d errors, %d/%d checks", s.Passed, s.Runs, s.Errors, s.ChecksPassed, s.Checks)
	if s.MeanToolF1 != nil {
		p.printf(", tool F1 %.1f%%", *s.MeanToolF1*100)
	}
	if s.Criteria > 0 {
		p.printf(", criteria %d/%d", s.CriteriaPassed, s.Criteria)
	}
	if s.ReportedCost != nil {
		p.printf(", reported cost $%.6f", *s.ReportedCost)
	}
	if s.K > 1 {
		p.printf(", pass@%d %.1f%%, pass^%d %.1f%%", s.K, s.PassAtK*100, s.K, s.PassAllK*100)
	}
	p.printf("\n")
}
