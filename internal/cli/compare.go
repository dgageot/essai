package cli

import (
	"context"
	"errors"
	"io"

	"essai/internal/eval"
	"essai/internal/results"
)

func compare(ctx context.Context, out io.Writer, o options, args []string) error {
	md := o.plan.Output == eval.OutputMarkdown
	if o.plan.Output != "" && o.plan.Output != eval.OutputText && !md {
		return errors.New("compare: expected --format text or markdown")
	}

	left, err := results.Resolve(o.root, args[0])
	if err != nil {
		return err
	}

	right, err := results.Resolve(o.root, args[1])
	if err != nil {
		return err
	}

	c, err := results.Compare(ctx, left, right)
	if err != nil {
		return err
	}

	p := printer{w: out}
	if !md {
		p = newTextPrinter(out)
	}

	headers := []string{"Metric", "Baseline", "Candidate", "Delta"}

	if md {
		p.printf("## Essai comparison\n\n- Baseline: %s\n- Candidate: %s\n\n", cell(c.Baseline), cell(c.Candidate))

		p.printf("| %s | %s | %s | %s |\n", headers[0], headers[1], headers[2], headers[3])
		p.printf("|---|---:|---:|---:|\n")

		for _, row := range c.Metrics {
			p.printf("| %s | %s | %s | %s |\n", row[0], row[1], row[2], row[3])
		}
	} else {
		p.printf("Baseline: %s\nCandidate: %s\n\n", c.Baseline, c.Candidate)

		metrics := make([][]string, 0, len(c.Metrics))
		for i := range c.Metrics {
			metrics = append(metrics, c.Metrics[i][:])
		}

		p.table(headers, metrics, 1, 2, 3)
	}

	p.printf("\n%d matched, %d improved, %d regressed, %d unchanged\n", c.Matched, c.Improved, c.Regressed, c.Unchanged)

	verdict := "not significant"
	if c.PValue < 0.05 {
		verdict = "significant"
	}

	p.printf("\nPaired sign test (two-sided): p=%.4g, %s at 0.05\n", c.PValue, verdict)

	if len(c.Details) > 0 {
		p.printf("\n")
	}

	for _, detail := range c.Details {
		if md {
			detail = cell(detail)
		}

		p.printf("- %s\n", detail)
	}

	regression := o.gate && -c.Delta > o.maxRegression
	if o.gate {
		status := p.status(eval.StatusPass)
		if regression {
			status = p.status(eval.StatusFail)
		}

		p.printf("\nRegression gate: %s (maximum pass-rate drop %.8g pp)\n", status, o.maxRegression*100)
	}

	if p.err != nil {
		return p.err
	}

	if regression {
		return ErrChecksFailed
	}

	return nil
}
