// Package cli handles Essai commands and reports.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"essai/internal/eval"
)

const usage = `Usage: essai run [campaign.yaml]
       essai validate [campaign.yaml]

Run one campaign, or check the YAML without running commands.
The campaign lists scenario files or patterns relative to its directory.
Each file defines one scenario. Fixture paths are relative to that file.
If you omit the path, Essai looks for essai.yaml in the current directory.
Each attempt uses a fresh directory: setup, run, checks, teardown.
Scenario checks run locally unless you set check_prefix. Only use trusted YAML files.
Exit codes: 0 passed, 1 failed checks, 2 configuration or execution error.`

// Campaign errors are already detailed in the report.
var (
	ErrChecksFailed = errors.New("one or more checks failed")
	ErrExecution    = errors.New("one or more scenarios encountered execution errors")
)

// Run executes a command and writes its output to out.
func Run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		_, err := fmt.Fprintln(out, usage)
		return err
	}
	if len(args) < 1 || len(args) > 2 || (args[0] != "run" && args[0] != "validate") {
		return errors.New("invalid arguments: use essai run [campaign.yaml] or essai validate [campaign.yaml]")
	}
	path := "essai.yaml"
	if len(args) == 2 {
		path = args[1]
	} else if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("no essai.yaml in the current directory. Specify a campaign: essai %s <campaign.yaml>", args[0])
	}
	c, err := eval.Load(path)
	if err != nil {
		return err
	}
	if args[0] == "validate" {
		_, err := fmt.Fprintf(out, "Valid: %d scenarios, %d runs\n", len(c.Scenarios), len(c.Scenarios)*c.Repeat)
		return err
	}

	p := printer{w: out}
	report := c.Run(ctx, func(r eval.Result) {
		if c.Output == "text" {
			printResult(&p, r)
		}
	})
	if c.Output == "json" {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			return fmt.Errorf("write report: %w", err)
		}
	} else {
		printSummary(&p, report.Summary)
		if p.err != nil {
			return fmt.Errorf("write report: %w", p.err)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if report.Summary.Errors > 0 {
		return ErrExecution
	}
	if report.Summary.Passed < report.Summary.Runs {
		return ErrChecksFailed
	}
	return nil
}
