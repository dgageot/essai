package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"essai/internal/eval"
)

const usage = `Usage: essai run [campaign.yaml]
       essai validate [campaign.yaml]

Run each agent on all scenarios, or check the YAML without running commands.
The campaign lists scenario files or patterns relative to its directory.
Each file defines one scenario. Fixture paths are relative to that file.
If you omit the path, Essai looks for essai.yaml in the current directory.
Agents and judges use the campaign sandbox unless they specify their own.
Without a sandbox, commands run on this computer. Only use trusted YAML files.
Exit codes: 0 passed, 1 failed checks, 2 configuration or execution error.`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := cli(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

type printer struct {
	w   io.Writer
	err error
}

func (p *printer) printf(format string, args ...any) {
	if p.err == nil {
		_, p.err = fmt.Fprintf(p.w, format, args...)
	}
}

func cli(ctx context.Context, args []string, out, diagnostics io.Writer) int {
	p := printer{w: out}
	code := runCLI(ctx, args, &p, diagnostics)
	if p.err != nil {
		_, _ = fmt.Fprintln(diagnostics, p.err)
		return 2
	}
	return code
}

func runCLI(ctx context.Context, args []string, out *printer, diagnostics io.Writer) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		out.printf("%s\n", usage)
		return 0
	}
	if len(args) < 1 || len(args) > 2 || (args[0] != "run" && args[0] != "validate") {
		_, _ = fmt.Fprintln(diagnostics, usage)
		return 2
	}
	path := "essai.yaml"
	if len(args) == 2 {
		path = args[1]
	} else if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		_, _ = fmt.Fprintf(diagnostics, "No essai.yaml in the current directory. Specify a campaign: essai %s <campaign.yaml>\n", args[0])
		return 2
	}
	c, err := eval.Load(path)
	if err != nil {
		_, _ = fmt.Fprintln(diagnostics, err)
		return 2
	}
	if args[0] == "validate" {
		out.printf("Valid: %d agents, %d scenarios, %d runs\n", len(c.Agents), len(c.Scenarios), len(c.Agents)*len(c.Scenarios)*c.Repeat)
		return 0
	}
	code := 0
	report := c.Run(ctx, func(r eval.Result) {
		switch r.Status {
		case "fail":
			code = max(code, 1)
		case "error":
			code = 2
		}
		if c.Output == "text" {
			printResult(out, r)
		}
	})
	if c.Output == "json" {
		enc := json.NewEncoder(out.w)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			_, _ = fmt.Fprintln(diagnostics, err)
			return 2
		}
	} else {
		for _, s := range report.Summaries {
			printSummary(out, s)
		}
	}
	if ctx.Err() != nil {
		_, _ = fmt.Fprintln(diagnostics, ctx.Err())
		return 2
	}
	return code
}

func printResult(out *printer, r eval.Result) {
	out.printf("%-5s %s / %s #%d (%dms)\n", strings.ToUpper(r.Status), r.Agent, r.Scenario, r.Attempt, r.DurationMS)
	if r.Error != "" {
		out.printf("  %s\n", r.Error)
	}
	for _, c := range r.Checks {
		if c.Passed {
			continue
		}
		out.printf("  %s %q", c.Kind, c.Name)
		if detail := cmp.Or(c.Error, c.Reason); detail != "" {
			out.printf(": %s", detail)
		}
		out.printf("\n")
	}
}

func printSummary(out *printer, s eval.Summary) {
	out.printf("%s: %d/%d passed, %d errors, %d/%d checks", s.Agent, s.Passed, s.Runs, s.Errors, s.ChecksPassed, s.Checks)
	if s.MeanToolF1 != nil {
		out.printf(", tool F1 %.1f%%", *s.MeanToolF1*100)
	}
	if s.Criteria > 0 {
		out.printf(", criteria %d/%d", s.CriteriaPassed, s.Criteria)
	}
	if s.ReportedCost != nil {
		out.printf(", reported cost $%.6f", *s.ReportedCost)
	}
	if s.K > 1 {
		out.printf(", pass@%d %.1f%%, pass^%d %.1f%%", s.K, s.PassAtK*100, s.K, s.PassAllK*100)
	}
	out.printf("\n")
}
