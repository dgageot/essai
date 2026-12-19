package cli

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"essai/internal/eval"
	"essai/internal/results"
)

type options struct {
	plan             eval.Overrides
	validate, failed bool
	root             string
	gate             bool
	maxRegression    float64
}

func newCommand() *cobra.Command {
	root := &cobra.Command{
		Use: "essai", Short: "Essai evaluates AI agents against reusable scenarios.",
		SilenceUsage: true, SilenceErrors: true,
	}
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return fmt.Errorf("%w: %w", errInvalidArguments, err)
	})

	root.AddCommand(
		newCampaignCommand("run", "Run a campaign (default: essai.yaml)"),
		newCampaignCommand("list", "List selected scenarios"),
		newSavedCommand("history", "List saved runs, newest first", cobra.NoArgs),
		newSavedCommand("inspect [run]", "Show attempts (default: latest)", cobra.MaximumNArgs(1)),
		newSavedCommand("resume <run>", "Run the unfinished attempts", cobra.ExactArgs(1)),
		newSavedCommand("retry <run>", "Resume and retry execution errors", cobra.ExactArgs(1)),
		newSavedCommand("compare <baseline> <candidate>", "Compare matching scenarios", cobra.ExactArgs(2)),
	)

	return root
}

func arguments(check cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := check(cmd, args); err != nil {
			return fmt.Errorf("%w: %w", errInvalidArguments, err)
		}

		return nil
	}
}

// pflag normally accepts --validate=false and consumes --validate as the
// value of --tag. Neither spelling should ever turn validation into a run.
func checkFlags(root *cobra.Command, args []string) error {
	if strings.HasPrefix(args[0], "-") {
		return errInvalidArguments
	}

	cmd, _, err := root.Find(args[:1])
	if err != nil {
		return nil // Let Cobra report the unknown command and suggestions.
	}

	cmd.InitDefaultHelpFlag()

	for i, arg := range args {
		if arg == "--" || arg == "-" || strings.HasPrefix(arg, "-h=") {
			return errInvalidArguments
		}

		key, ok := strings.CutPrefix(arg, "--")
		if !ok {
			continue
		}

		name, value, assigned := strings.Cut(key, "=")
		flag := cmd.Flags().Lookup(name)
		if flag == nil {
			continue
		}

		if flag.NoOptDefVal != "" {
			if assigned {
				return errInvalidArguments
			}

			continue
		}

		if !assigned && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			value = args[i+1]
		}

		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("%w: --%s needs a value", errInvalidArguments, name)
		}
	}

	return nil
}

func positive(dst *int) func(string) error {
	return func(value string) error {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 {
			return errors.New("expected a positive integer")
		}

		*dst = n
		return nil
	}
}

func newCampaignCommand(name, short string) *cobra.Command {
	var o options
	cmd := &cobra.Command{
		Use: name + " [campaign.yaml]", Short: short, Args: arguments(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := "essai.yaml"
			if len(args) == 1 {
				path = args[0]
			} else if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
				usage := cmd.CommandPath()
				if o.validate {
					usage += " --validate"
				}

				return fmt.Errorf("no essai.yaml in the current directory. Specify a campaign: %s <campaign.yaml>", usage)
			}

			c, err := eval.LoadWithOverrides(path, o.plan)
			if err != nil {
				return err
			}

			if o.validate || name == "list" {
				return plan(cmd.OutOrStdout(), c, name == "list")
			}

			return runCampaign(cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr(), c, nil, false)
		},
	}

	f := cmd.Flags()
	f.StringArrayVar(&o.plan.Tags, "tag", nil, "Select by `TAG` (repeatable)")
	f.StringArrayVar(&o.plan.Cases, "case", nil, "Select by `NAME` (repeatable)")

	if name == "run" {
		f.BoolVar(&o.validate, "validate", false, "Print the plan without running commands or saving results")
		f.Func("repeat", "Run each scenario `N` times (pass@N and pass^N)", positive(&o.plan.Repeat))
		f.Func("judge-repeat", "Grade each answer `N` times to measure judge agreement", positive(&o.plan.JudgeRepeat))
		f.Func("concurrency", "Allow `N` simultaneous attempts", positive(&o.plan.Concurrency))
		f.StringVar(&o.plan.Output, "format", "", "Output `FORMAT`: text, json, jsonl, junit or markdown")
	}

	return cmd
}

func newSavedCommand(use, short string, check cobra.PositionalArgs) *cobra.Command {
	var o options
	cmd := &cobra.Command{Use: use, Short: short, Args: arguments(check)}
	f := cmd.Flags()
	f.StringVar(&o.root, "results", eval.DefaultResults, "Search `DIR` for saved runs")

	switch cmd.Name() {
	case "history":
		cmd.RunE = func(cmd *cobra.Command, _ []string) error {
			return history(cmd.OutOrStdout(), o.root)
		}
	case "compare":
		f.StringVar(&o.plan.Output, "format", "", "Output `FORMAT`: text or markdown")
		f.BoolVar(&o.gate, "fail-on-regression", false, "Fail if the matched pass rate drops")
		f.Func("max-regression", "Allow a pass-rate drop of `FRACTION` (0 to 1)", func(arg string) error {
			v, err := strconv.ParseFloat(arg, 64)
			if err != nil || math.IsNaN(v) || v < 0 || v > 1 {
				return errors.New("expected a fraction from 0 to 1")
			}

			o.gate, o.maxRegression = true, v
			return nil
		})
		cmd.RunE = func(cmd *cobra.Command, args []string) error {
			return compare(cmd.Context(), cmd.OutOrStdout(), o, args)
		}
	default:
		if cmd.Name() == "inspect" {
			f.BoolVar(&o.failed, "failed", false, "Only show failed attempts and errors")
			f.StringArrayVar(&o.plan.Cases, "case", nil, "Select by `NAME` (repeatable)")
		}

		cmd.RunE = o.openRun
	}

	return cmd
}

func (o *options) openRun(cmd *cobra.Command, args []string) error {
	ref := "latest"
	if len(args) > 0 {
		ref = args[0]
	}

	dir, err := results.Resolve(o.root, ref)
	if err != nil {
		return err
	}

	previous, err := results.Open(dir)
	if err != nil {
		return err
	}

	if cmd.Name() == "inspect" {
		return inspect(cmd.Context(), cmd.OutOrStdout(), previous, *o)
	}

	m := previous.Metadata()
	c, err := eval.LoadWithOverrides(m.Campaign, m.Overrides)
	if err != nil {
		return err
	}

	return runCampaign(cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr(), c, previous, cmd.Name() == "retry")
}

func overview(out io.Writer, root *cobra.Command) error {
	p := printer{w: out}
	p.printf("%s\n\nUsage:\n", root.Short)

	for _, cmd := range root.Commands() {
		if cmd.IsAvailableCommand() && cmd.Name() != "completion" {
			p.printf("  essai %-30s %s\n", cmd.Use, cmd.Short)
		}
	}

	p.printf("\nRun options:\n")
	run, _, _ := root.Find([]string{"run"})
	run.Flags().VisitAll(func(f *pflag.Flag) {
		name, description := pflag.UnquoteUsage(f)
		p.printf("  %-17s %s\n", "--"+f.Name+" "+name, description)
	})

	p.printf(`
Use "essai <command> --help" for options or "essai completion --help".
Saved runs: use an ID, latest or a path. Only use trusted runs.

Exit codes:
  0  success
  1  failed checks or regression beyond the threshold
  2  configuration or execution error
`)
	return p.err
}
