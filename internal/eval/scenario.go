package eval

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"essai/internal/agent"
	"essai/internal/fingerprint"
	"essai/internal/workspace"
)

// YAMLHash identifies the exact bytes decoded for this scenario.
func (s Scenario) YAMLHash() string { return s.yamlHash }

// loadScenario reads one scenario before campaign filtering and validation.
// The name defaults to the file name. Paths are relative to the file.
func (open openDir) loadScenario(path string) (Scenario, error) {
	var s Scenario
	source, err := open.readYAML(path, &s)
	if err != nil {
		return Scenario{}, err
	}

	s.yamlHash = fingerprint.Bytes(source)
	dir := filepath.Dir(path)
	s.Name = cmp.Or(s.Name, strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
	s.Fixture = s.Fixture.resolve(dir)

	for _, command := range s.Expect.Checks {
		resolveCommand(dir, command)
	}

	return s, nil
}

func (s Scenario) validate(runner agent.Config, hasJudge bool) error {
	if strings.TrimSpace(s.Name) == "" || strings.TrimSpace(s.Input) == "" {
		return errors.New("expected a name and input")
	}

	if s.Expect.empty() {
		return errors.New("no checks")
	}

	if err := s.Expect.validate(hasJudge); err != nil {
		return fmt.Errorf("expect: %w", err)
	}

	return s.validateArgs(runner)
}

func (s Scenario) validateArgs(runner agent.Config) error {
	if len(s.Args) == 0 {
		return nil
	}

	if !runner.AcceptsArgs() {
		return errors.New("run.command needs an {args} argument")
	}

	for _, arg := range s.Args {
		if strings.ContainsRune(arg, 0) {
			return errors.New("argument contains a null byte")
		}
	}

	return nil
}

func (e Expectations) empty() bool {
	return e.Equals == nil && e.Tools == nil && e.MaxCost == nil &&
		len(e.Contains) == 0 && len(e.NotContains) == 0 && len(e.Regex) == 0 &&
		len(e.Criteria) == 0 && len(e.Checks) == 0
}

func (e Expectations) validate(hasJudge bool) error {
	if len(e.Criteria) > 0 && !hasJudge {
		return errors.New("criteria require a judge")
	}

	if e.MaxCost != nil && (*e.MaxCost < 0 || math.IsNaN(*e.MaxCost) || math.IsInf(*e.MaxCost, 0)) {
		return errors.New("invalid max_cost")
	}

	for _, values := range [][]string{e.Contains, e.NotContains, e.Regex, e.Criteria, e.Tools} {
		if slices.Contains(values, "") {
			return errors.New("empty expectation")
		}
	}

	for _, pattern := range e.Regex {
		if _, err := regexp.Compile(pattern); err != nil {
			return err
		}
	}

	for name, command := range e.Checks {
		if strings.TrimSpace(name) == "" {
			return errors.New("empty check name")
		}

		if err := workspace.ValidateCommand(command); err != nil {
			return fmt.Errorf("check %q: %w", name, err)
		}
	}

	return nil
}
