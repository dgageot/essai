package cli

import (
	"context"
	"errors"
	"io"
	"text/tabwriter"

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
		p = textPrinter(out)
	}

	rows := append([][4]string{{"Metric", "Baseline", "Candidate", "Delta"}}, c.Metrics...)

	if md {
		p.printf("## Essai comparison\n\n- Baseline: %s\n- Candidate: %s\n\n", cell(c.Baseline), cell(c.Candidate))

		for i, row := range rows {
			p.printf("| %s | %s | %s | %s |\n", row[0], row[1], row[2], row[3])

			if i == 0 {
				p.printf("|---|---:|---:|---:|\n")
			}
		}
	} else {
		p.printf("Baseline: %s\nCandidate: %s\n\n", c.Baseline, c.Candidate)

		table := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		p.w = table

		for _, row := range rows {
			p.printf("%s\t%s\t%s\t%s\n", row[0], row[1], row[2], row[3])
		}

		if err := table.Flush(); err != nil {
			return err
		}

		p.w = out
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
