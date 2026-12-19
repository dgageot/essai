package cli

import (
	"errors"
	"flag"
	"fmt"
	"math"
	"strconv"
	"strings"

	"essai/internal/eval"
)

type options struct {
	plan             eval.Overrides
	validate, failed bool
	root             string
	gate             bool
	maxRegression    float64
	args             []string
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

func parseOptions(command string, args []string) (options, error) {
	var o options
	f := flag.NewFlagSet(command, flag.ContinueOnError)

	if command == "run" || command == "list" {
		f.Func("tag", "", func(tag string) error {
			o.plan.Tags = append(o.plan.Tags, tag)
			return nil
		})
	} else {
		f.StringVar(&o.root, "results", eval.DefaultResults, "")
	}

	if command == "run" || command == "list" || command == "inspect" {
		f.Func("case", "", func(name string) error {
			o.plan.Cases = append(o.plan.Cases, name)
			return nil
		})
	}

	if command == "run" || command == "compare" {
		f.StringVar(&o.plan.Output, "format", "", "")
	}

	switch command {
	case "run":
		f.BoolVar(&o.validate, "validate", false, "")
		f.Func("repeat", "", positive(&o.plan.Repeat))
		f.Func("judge-repeat", "", positive(&o.plan.JudgeRepeat))
		f.Func("concurrency", "", positive(&o.plan.Concurrency))
	case "inspect":
		f.BoolVar(&o.failed, "failed", false, "")
	case "compare":
		f.BoolVar(&o.gate, "fail-on-regression", false, "")
		f.Func("max-regression", "", func(arg string) error {
			v, err := strconv.ParseFloat(arg, 64)
			if err != nil || math.IsNaN(v) || v < 0 || v > 1 {
				return errors.New("expected a fraction from 0 to 1")
			}

			o.gate, o.maxRegression = true, v
			return nil
		})
	}

	// Parse one option at a time so flags can follow positional arguments.
	// Never consume a flag (especially --validate) as another flag's value.
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]

		if !strings.HasPrefix(arg, "-") {
			o.args = append(o.args, arg)
			continue
		}

		key, ok := strings.CutPrefix(arg, "--")
		name, value, assigned := strings.Cut(key, "=")
		if !ok || f.Lookup(name) == nil {
			return o, fmt.Errorf("%w: unknown option %s", errInvalidArguments, arg)
		}

		switch name {
		case "validate", "failed", "fail-on-regression":
			if assigned {
				return o, errInvalidArguments
			}

			value = "true"
		default:
			if !assigned && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
				value, args = args[0], args[1:]
			}

			if strings.TrimSpace(value) == "" {
				return o, fmt.Errorf("%w: --%s needs a value", errInvalidArguments, name)
			}
		}

		if err := f.Set(name, value); err != nil {
			return o, fmt.Errorf("%w: --%s: %w", errInvalidArguments, name, err)
		}
	}

	return o, nil
}
