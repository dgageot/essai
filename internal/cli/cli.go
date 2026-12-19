// Package cli handles Essai commands and reports.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"essai/internal/eval"
	"essai/internal/results"
)

const usage = `Essai evaluates AI agents against reusable scenarios.

Usage:
  essai run     [campaign.yaml]         Run a campaign (default: essai.yaml)
  essai list    [campaign.yaml]         List selected scenarios
  essai history                         List saved runs, newest first
  essai inspect [run] [--failed]        Show attempts (default: latest)
  essai resume  <run>                   Run the unfinished attempts
  essai retry   <run>                   Resume and retry execution errors
  essai compare <baseline> <candidate>  Compare matching scenarios

Run options:
  --validate       Print the plan without running commands or saving results
  --tag TAG        Select scenarios with any requested tag (also for list)
  --case NAME      Select by name; repeat for a set (also for list and inspect)
  --repeat N       Run each scenario N times (pass@N and pass^N)
  --judge-repeat N Grade each answer N times to measure judge agreement
  --concurrency N  Override simultaneous attempts
  --format FORMAT  text, json, jsonl, junit or markdown

Saved runs:
  Runs are saved in .essai/results by default. Use an ID, latest or a path.
  Use --results DIR to search another directory. Only use trusted runs.

  compare --fail-on-regression   Fail if the matched pass rate drops
          --max-regression 0.02  Allow a drop of up to 2 percentage points
          --format markdown      Print a Markdown comparison

Exit codes:
  0  success
  1  failed checks or regression beyond the threshold
  2  configuration or execution error`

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
	if len(args) == 0 {
		// Nothing ran, so this is not a success: the help is a diagnostic.
		if _, err := fmt.Fprintln(diagnostics, usage); err != nil {
			return err
		}

		return ErrUsage
	}

	command := args[0]
	if command == "--help" || command == "-h" {
		if len(args) != 1 {
			return errInvalidArguments
		}

		_, err := fmt.Fprintln(out, usage)
		return err
	}

	o, err := parseOptions(command, args[1:])
	if err != nil {
		return err
	}

	switch command {
	case "run", "list":
		if len(o.args) > 1 {
			return errInvalidArguments
		}

		path := "essai.yaml"
		if len(o.args) == 1 {
			path = o.args[0]
		} else if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("no essai.yaml in the current directory. Specify a campaign: essai %s <campaign.yaml>", strings.Join(args, " "))
		}

		c, err := eval.LoadWithOverrides(path, o.plan)
		if err != nil {
			return err
		}

		if o.validate || command == "list" {
			return plan(out, c, command == "list")
		}

		return runCampaign(ctx, out, diagnostics, c, nil, false)

	case "history":
		if len(o.args) != 0 {
			return errInvalidArguments
		}

		return history(out, o.root)

	case "compare":
		return compare(ctx, out, o)

	case "inspect", "resume", "retry":
		if command == "inspect" && len(o.args) == 0 {
			o.args = []string{"latest"}
		}

		if len(o.args) != 1 {
			return errInvalidArguments
		}

		dir, err := results.Resolve(o.root, o.args[0])
		if err != nil {
			return err
		}

		previous, err := results.Open(dir)
		if err != nil {
			return err
		}

		if command == "inspect" {
			return inspect(ctx, out, previous, o)
		}

		c, err := previous.Campaign(ctx)
		if err != nil {
			return err
		}

		return runCampaign(ctx, out, diagnostics, c, previous, command == "retry")

	default:
		return errInvalidArguments
	}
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
	p := printer{w: out}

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
