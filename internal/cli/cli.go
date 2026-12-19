// Package cli handles Essai commands and reports.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"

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
	p := newTextPrinter(out)
	var rows [][]string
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

			rows = append(rows, []string{s.Name, file, fixture, strconv.Itoa(len(s.Expect.Checks)), strconv.Itoa(n), strings.Join(s.Tags, ",")})
		}
	}

	if list {
		p.table([]string{"SCENARIO", "FILE", "FIXTURE", "CHECKS", "CRITERIA", "TAGS"}, rows, 3, 4)
	}

	p.printf("Valid: %d scenarios, %d runs, concurrency %d\n", len(c.Scenarios), len(c.Scenarios)*c.Repeat, c.Concurrency)
	p.printf("Up to %d fixture copies, %d command checks, %d judge calls\n", fixtures*c.Repeat, checks*c.Repeat, c.PlannedJudgeCalls())

	return p.err
}

func runCampaign(ctx context.Context, out, diagnostics io.Writer, c *eval.Campaign, previous *results.Reader, retry bool) error {
	recorder := results.New(c, previous)
	progress := newProgress(diagnostics, c)
	enc := json.NewEncoder(out)
	p := newTextPrinter(out)

	onEvent := func(e eval.Event) error {
		progress.event(e)
		if e.Result == nil {
			return nil
		}

		if c.Output == eval.OutputJSONL {
			progress.clear()
			return enc.Encode(e.Result)
		}

		if c.Output == eval.OutputText && e.Result.Status != eval.StatusPass {
			progress.clear()
			p.result(*e.Result)
		}

		return p.err
	}

	run, err := recorder.Run(ctx, results.Options{
		Retry:   retry,
		Live:    progress.width > 0,
		OnDir:   progress.header,
		OnEvent: onEvent,
	})
	if run == nil {
		return err
	}

	progress.clear()

	// Finish reporting even when the campaign was canceled.
	ctx = context.WithoutCancel(ctx)
	s := run.Summary

	switch c.Output {
	case eval.OutputJSON:
		err = errors.Join(err, writeJSON(ctx, out, run))
	case eval.OutputJUnit:
		err = errors.Join(err, writeJUnit(ctx, out, run))
	case eval.OutputMarkdown:
		err = errors.Join(err, writeMarkdown(out, run))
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
