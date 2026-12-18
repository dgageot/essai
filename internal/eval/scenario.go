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
	"essai/internal/workspace"
)

// Scenario is one task: what to ask, the files to start from, and what to
// expect. It can run in any campaign.
type Scenario struct {
	Name    string       `yaml:"name"`
	Input   string       `yaml:"input"`
	Args    []string     `yaml:"args"`
	Fixture Fixture      `yaml:"fixture"`
	Expect  Expectations `yaml:"expect"`
}

// Expectations describe a successful attempt.
type Expectations struct {
	Equals      *string             `yaml:"equals"`
	Contains    []string            `yaml:"contains"`
	NotContains []string            `yaml:"not_contains"`
	Regex       []string            `yaml:"regex"`
	Tools       []string            `yaml:"tools"`
	MaxCost     *float64            `yaml:"max_cost"`
	Criteria    []string            `yaml:"criteria"`
	Checks      map[string][]string `yaml:"checks"`
}

// loadScenario reads one scenario and checks that the campaign can run it.
// The name defaults to the file name. Paths are relative to the file.
func loadScenario(path string, c *Campaign) (Scenario, error) {
	var s Scenario
	if err := readYAML(path, &s); err != nil {
		return Scenario{}, err
	}
	dir := filepath.Dir(path)
	s.Name = cmp.Or(s.Name, strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
	s.Fixture = s.Fixture.resolve(dir)
	for _, command := range s.Expect.Checks {
		resolveCommand(dir, command)
	}
	if err := s.validate(c.Runner, c.Judge != nil); err != nil {
		return Scenario{}, err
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
	if err := s.validateArgs(runner); err != nil {
		return err
	}
	return s.Fixture.validate()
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
