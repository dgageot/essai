// Package cli handles Essai commands and reports.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"essai/internal/eval"
	"essai/internal/results"
)

var (
	ErrChecksFailed = errors.New("one or more checks failed")
	ErrExecution    = errors.New("one or more scenarios encountered execution errors")
	// ErrUsage reports that Essai printed its help because it had no command.
	ErrUsage            = errors.New("no command")
	errInvalidArguments = errors.New("invalid arguments: see essai --help")
)

// Run is the non-interactive entry point.
func Run(ctx context.Context, args []string, out io.Writer) error {
	return RunWithProgress(ctx, args, out, io.Discard)
}

func RunWithProgress(ctx context.Context, args []string, out, diagnostics io.Writer) error {
	root := newCommand()
	root.SetOut(out)
	root.SetErr(diagnostics)

	if len(args) == 0 {
		// No command ran, so help is a diagnostic, not a successful report.
		if err := overview(diagnostics, root); err != nil {
			return err
		}

		return ErrUsage
	}

	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		return overview(out, root)
	}

	if err := checkFlags(root, args); err != nil {
		return err
	}

	root.SetArgs(args)
	cmd, err := root.ExecuteContextC(ctx)
	if err != nil && cmd == root {
		return fmt.Errorf("%w: %w", errInvalidArguments, err)
	}

	return err
}

func plan(out io.Writer, c *eval.Campaign, list bool) error {
	table := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	p := printer{w: table}

	if list {
		p.printf("SCENARIO\tFILE\tFIXTURE\tCHECKS\tCRITERIA\tTAGS\n")
	}

	var fixtures, checks int

	for _, s := range c.Scenarios {
		fixture := "-"
		if s.Fixture != "" {
			fixture = filepath.Base(string(s.Fixture))
			fixtures++
		}

		checks += len(s.Expect.Checks)
		n := len(s.Expect.Criteria)

		if list {
			file, err := filepath.Rel(filepath.Dir(c.Path), s.Path)
			if err != nil {
				return err
			}

			p.printf("%s\t%s\t%s\t%d\t%d\t%s\n", s.Name, file, fixture, len(s.Expect.Checks), n, strings.Join(s.Tags, ","))
		}
	}

	p.printf("Valid: %d scenarios, %d runs, concurrency %d\n", len(c.Scenarios), len(c.Scenarios)*c.Repeat, c.Concurrency)
	p.printf("Up to %d fixture copies, %d command checks, %d judge calls\n", fixtures*c.Repeat, checks*c.Repeat, c.PlannedJudgeCalls())

	return errors.Join(p.err, table.Flush())
}

func runCampaign(ctx context.Context, out, diagnostics io.Writer, c *eval.Campaign, previous *results.Store, retry bool) (err error) {
	var ordered *orderedReport
	if c.Output == eval.OutputJSON {
		ordered, err = newOrderedReport()
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, ordered.close()) }()
	}

	var parent string
	if previous != nil {
		parent = previous.Dir
	}

	store, err := results.Create(ctx, c, parent)
	if err != nil {
		return fmt.Errorf("create results: %w", err)
	}

	progress := newProgress(diagnostics, c)
	progress.printf("Results: %s\n", store.Dir)

	enc := json.NewEncoder(out)
	p := textPrinter(out)

	publish := func(r eval.Result) error {
		if err := store.Append(r); err != nil {
			return fmt.Errorf("save attempt: %w", err)
		}

		if ordered != nil {
			return ordered.append(r)
		}

		if c.Output == eval.OutputJSONL {
			progress.clear()
			return enc.Encode(r)
		}

		if c.Output == eval.OutputText && r.Status != eval.StatusPass {
			progress.clear()
			p.result(r)
		}

		return p.err
	}

	opts := eval.Options{Live: progress.width > 0}
	if previous != nil {
		opts.Replay = func(add func(eval.Result) error) error {
			return previous.Replay(ctx, retry, func(r eval.Result) error {
				if err := add(r); err != nil {
					return err
				}
				progress.record(r)
				progress.reused++
				return publish(r)
			})
		}
	}

	opts.OnEvent = func(e eval.Event) error {
		progress.event(e)
		if e.Result == nil {
			return nil
		}

		return publish(*e.Result)
	}

	report, err := c.Execute(ctx, opts)
	progress.clear()
	s := report.Summary
	err = errors.Join(err, store.Finish(s))

	switch c.Output {
	case eval.OutputJSON:
		err = errors.Join(err, ordered.write(out, s))
	case eval.OutputJUnit:
		err = errors.Join(err, junit(context.WithoutCancel(ctx), out, store, s))
	case eval.OutputMarkdown:
		err = errors.Join(err, markdown(out, store.Metadata().ID, s))
	case eval.OutputText:
		p.summary(s)
		err = errors.Join(err, p.err)
	}

	if c.Output != eval.OutputText {
		progress.summary(s)
	}

	if err != nil {
		return err
	}

	if s.Errors > 0 {
		return ErrExecution
	}

	if s.Failed > 0 {
		return ErrChecksFailed
	}

	return nil
}
