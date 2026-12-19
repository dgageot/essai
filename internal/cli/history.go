package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"essai/internal/agent"
	"essai/internal/eval"
	"essai/internal/results"
)

func history(out io.Writer, root string) error {
	runs, err := results.History(root)
	if err != nil {
		return err
	}

	if len(runs) == 0 {
		_, err := fmt.Fprintf(out, "No saved runs in %s\n", root)
		return err
	}

	p := newTextPrinter(out)
	rows := make([][]string, 0, len(runs))

	for _, m := range runs {
		passed, failed, errs := "-", "-", "-"
		if m.Counts != nil {
			passed = strconv.Itoa(m.Counts.Passed)
			failed = strconv.Itoa(m.Counts.Failed)
			errs = strconv.Itoa(m.Counts.Errors)
		}

		rows = append(rows, []string{m.ID, m.Started.Format(time.RFC3339), filepath.Base(m.Campaign), string(m.Status), passed, failed, errs})
	}

	p.table([]string{"RUN", "STARTED", "CAMPAIGN", "STATUS", "PASSED", "FAILED", "ERRORS"}, rows, 4, 5, 6)
	return p.err
}

func inspect(ctx context.Context, out io.Writer, run *results.Reader, o options) error {
	m := run.Metadata()

	for _, name := range o.plan.Cases {
		if m.Scenarios[name] == "" {
			return fmt.Errorf("no scenario %q in %s", name, m.ID)
		}
	}

	p := newTextPrinter(out)
	p.printf("Run: %s (%s)\nCampaign: %s\nStarted: %s, repeat %d, concurrency %d\n", m.ID, m.Status, m.Campaign, m.Started.Format(time.RFC3339), m.Repeat, m.Concurrency)

	s, err := run.Summary()
	switch {
	case err == nil:
		// Keep the run totals, but don't list unrelated cases in a filtered view.
		if len(o.plan.Cases) > 0 {
			s.Scenarios = slices.DeleteFunc(s.Scenarios, func(item eval.ScenarioSummary) bool {
				return !slices.Contains(o.plan.Cases, item.Name)
			})
		}

		p.summary(s)

		if s.StopReason != "" {
			p.printf("Stopped: %s\n", s.StopReason)
		}
	case m.Status == results.StatusRunning && errors.Is(err, os.ErrNotExist):
		p.printf("INCOMPLETE: no summary saved\n")
	default:
		return err
	}

	if p.err != nil {
		return p.err
	}

	return run.Visit(ctx, func(r eval.Result) error {
		if (o.failed && r.Status == eval.StatusPass) || (len(o.plan.Cases) > 0 && !slices.Contains(o.plan.Cases, r.Scenario)) {
			return nil
		}

		p.printf("\n%s %s #%d (%dms)\n", p.status(r.Status), r.Scenario, r.Attempt, r.DurationMS)
		p.printf("  Input: %q\n  Response: %q\n", r.Input, r.Response)

		if len(r.Args) > 0 {
			p.printf("  Args: %q\n", r.Args)
		}

		if r.Tools != nil {
			p.printf("  Tools: %q\n", r.Tools)
		}

		for _, check := range r.Checks {
			p.printf("  %s ", p.verdictLabel(check.Passed, check.Error))
			p.check(check)

			for i, v := range check.Judgments {
				p.printf("    Judge #%d %s: %s\n", i+1, p.verdictLabel(v.Passed, v.Error), cmp.Or(v.Error, v.Reason))
			}
		}

		if r.Error != "" {
			p.printf("  Error: %s\n", r.Error)
		}

		p.printf("  Phase timings:")
		for _, phase := range []eval.Phase{eval.PhaseFixture, eval.PhaseSetup, eval.PhaseRun, eval.PhaseChecks, eval.PhaseJudgeWait, eval.PhaseJudge, eval.PhaseTeardown} {
			if ms, ok := r.Timings[phase]; ok {
				p.printf(" %s %dms", phase, ms)
			}
		}
		p.printf("\n")

		if r.InputTokens+r.OutputTokens > 0 || r.Cost != nil {
			p.usage("Agent", r.Usage)
		}

		if r.JudgeCalls > 0 {
			p.usage(fmt.Sprintf("Judge (%d calls)", r.JudgeCalls), r.JudgeUsage)
		}

		return p.err
	})
}

func (p *printer) usage(label string, u agent.Usage) {
	p.printf("  %s: %d tokens in, %d out", label, u.InputTokens, u.OutputTokens)
	if u.Cost != nil {
		p.printf(", $%.6f", *u.Cost)
	}
	p.printf("\n")
}

func (t terminal) verdictLabel(passed bool, problem string) string {
	switch {
	case problem != "":
		return t.status(eval.StatusError)
	case passed:
		return t.status(eval.StatusPass)
	default:
		return t.status(eval.StatusFail)
	}
}
