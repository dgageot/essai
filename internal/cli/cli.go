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
  essai run     [--validate] [campaign.yaml]  Run a campaign
  essai list    [campaign.yaml]               List the scenarios of a campaign
  essai resume  <run-directory>               Run the unfinished attempts
  essai retry   <run-directory>               Same, and rerun execution errors
  essai compare <baseline> <candidate>        Compare two run directories

Options:
  --validate  Check the campaign and print its plan, without running it

Campaigns:
  The default campaign is essai.yaml in the current directory.
  Paths are relative to the campaign. A fixture is relative to its scenario.
  Set concurrency to run several attempts at once.
  Only use trusted YAML and saved runs: their commands run on your computer.

Saved runs:
  A campaign that sets results saves each run in a new directory.
  A retry never reruns a failed expectation: that would inflate the scores.

Output:
  Progress goes to stderr. The report goes to stdout as text, json or jsonl.

Exit codes:
  0  all checks passed
  1  one or more checks failed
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
	switch command {
	case "compare":
		if len(args) != 3 {
			return errInvalidArguments
		}
		return results.Compare(ctx, out, args[1], args[2])
	case "--help", "-h":
		if len(args) != 1 {
			return errInvalidArguments
		}
		_, err := fmt.Fprintln(out, usage)
		return err
	case "resume", "retry":
		if len(args) != 2 {
			return errInvalidArguments
		}
		previous, err := results.Open(args[1])
		if err != nil {
			return err
		}
		c, err := previous.Campaign(ctx)
		if err != nil {
			return err
		}
		return runCampaign(ctx, out, diagnostics, c, previous, command == "retry")
	case "run", "list":
	default:
		return errInvalidArguments
	}
	var validate bool
	var paths []string
	for _, arg := range args[1:] {
		switch {
		case arg == "--validate" && command == "run":
			validate = true
		case strings.HasPrefix(arg, "-"):
			return errInvalidArguments
		default:
			paths = append(paths, arg)
		}
	}
	if len(paths) > 1 {
		return errInvalidArguments
	}
	path := "essai.yaml"
	if len(paths) == 1 {
		path = paths[0]
	} else if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("no essai.yaml in the current directory. Specify a campaign: essai %s <campaign.yaml>", strings.Join(args, " "))
	}
	c, err := eval.Load(path)
	if err != nil {
		return err
	}
	if validate || command == "list" {
		return plan(out, c, command == "list")
	}
	return runCampaign(ctx, out, diagnostics, c, nil, false)
}

func plan(out io.Writer, c *eval.Campaign, list bool) error {
	table := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	p := printer{w: table}
	if list {
		p.printf("SCENARIO\tFILE\tFIXTURE\tCHECKS\tCRITERIA\tTAGS\n")
	}
	var fixtures, checks, calls int
	for _, s := range c.Scenarios {
		fixture := "-"
		if s.Fixture != "" {
			fixture = filepath.Base(string(s.Fixture))
			fixtures++
		}
		checks += len(s.Expect.Checks)
		n := len(s.Expect.Criteria)
		if n > 0 && c.Judge.Batch {
			calls++
		} else {
			calls += n
		}
		if list {
			file, err := filepath.Rel(filepath.Dir(c.Path), s.Path)
			if err != nil {
				return err
			}
			p.printf("%s\t%s\t%s\t%d\t%d\t%s\n", s.Name, file, fixture, len(s.Expect.Checks), n, strings.Join(s.Tags, ","))
		}
	}
	p.printf("Valid: %d scenarios, %d runs, concurrency %d\n", len(c.Scenarios), len(c.Scenarios)*c.Repeat, c.Concurrency)
	p.printf("Up to %d fixture copies, %d command checks, %d judge calls\n", fixtures*c.Repeat, checks*c.Repeat, calls*c.Repeat)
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
	var store *results.Store
	if c.Results != "" {
		var parent string
		if previous != nil {
			parent = previous.Dir
		}
		store, err = results.Create(ctx, c, parent)
		if err != nil {
			return fmt.Errorf("create results: %w", err)
		}
	}
	progress := newProgress(diagnostics, c)
	if store != nil {
		progress.printf("Results: %s\n", store.Dir)
	}
	enc := json.NewEncoder(out)
	p := printer{w: out}
	publish := func(r eval.Result) error {
		if store != nil {
			if err := store.Append(r); err != nil {
				return fmt.Errorf("save attempt: %w", err)
			}
		}
		if ordered != nil {
			return ordered.append(r)
		}
		if c.Output == eval.OutputJSONL {
			progress.clear()
			return enc.Encode(r)
		}
		if r.Status != eval.StatusPass {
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
	if store != nil {
		err = errors.Join(err, store.Finish(s))
	}
	switch c.Output {
	case eval.OutputJSON:
		err = errors.Join(err, ordered.write(out, s))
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
