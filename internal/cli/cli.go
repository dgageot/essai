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

// defaultCampaign is the campaign of a project that uses Essai.
const defaultCampaign = "essai.yaml"

// The report already describes these errors in detail.
var (
	ErrChecksFailed = errors.New("one or more checks failed")
	ErrExecution    = errors.New("one or more scenarios encountered execution errors")
)

var errInvalidArguments = errors.New("invalid arguments: use essai run [campaign.yaml] or essai validate [campaign.yaml]")

// Run executes a command and writes its output to out.
func Run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		_, err := fmt.Fprintln(out, usage)
		return err
	}
	if len(args) == 0 || len(args) > 2 {
		return errInvalidArguments
	}
	command, paths := args[0], args[1:]
	if command != "run" && command != "validate" {
		return errInvalidArguments
	}

	path, err := campaignPath(command, paths)
	if err != nil {
		return err
	}
	campaign, err := eval.Load(path)
	if err != nil {
		return err
	}
	if command == "validate" {
		return validateCampaign(out, campaign)
	}
	return runCampaign(ctx, out, campaign)
}

// campaignPath returns the campaign named on the command line, or the default one.
func campaignPath(command string, paths []string) (string, error) {
	if len(paths) > 0 {
		return paths[0], nil
	}
	if _, err := os.Stat(defaultCampaign); errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("no %s in the current directory. Specify a campaign: essai %s <campaign.yaml>", defaultCampaign, command)
	}
	return defaultCampaign, nil
}

// validateCampaign reports the size of a campaign that loaded without errors.
func validateCampaign(out io.Writer, c *eval.Campaign) error {
	_, err := fmt.Fprintf(out, "Valid: %d scenarios, %d runs\n", len(c.Scenarios), len(c.Scenarios)*c.Repeat)
	return err
}

// runCampaign returns an error unless every attempt passed.
func runCampaign(ctx context.Context, out io.Writer, c *eval.Campaign) error {
	report, err := runAndReport(ctx, out, c)
	if err != nil {
		return fmt.Errorf("write report: %w", err)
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

// runAndReport runs a campaign and writes its report. The text format shows
// each result as soon as it is known. The JSON format is a single document.
func runAndReport(ctx context.Context, out io.Writer, c *eval.Campaign) (eval.Report, error) {
	if c.Output == eval.OutputJSON {
		report := c.Run(ctx, nil)
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		return report, encoder.Encode(report)
	}
	p := printer{w: out}
	report := c.Run(ctx, p.result)
	p.summary(report.Summary)
	return report, p.err
}
