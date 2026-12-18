package eval

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"essai/internal/workspace"
)

type Scenario struct {
	Name    string       `yaml:"name"`
	Input   string       `yaml:"input"`
	Args    []string     `yaml:"args"`
	Fixture string       `yaml:"fixture"`
	Expect  Expectations `yaml:"expect"`
}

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

func loadScenario(path string, c *Campaign) (Scenario, error) {
	var s Scenario
	if err := readYAML(path, &s); err != nil {
		return s, err
	}
	s.Name = cmp.Or(s.Name, strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
	if strings.TrimSpace(s.Name) == "" || strings.TrimSpace(s.Input) == "" {
		return s, errors.New("expected a name and input")
	}
	if s.Expect.empty() {
		return s, errors.New("no checks")
	}
	for _, command := range s.Expect.Checks {
		resolveCommand(filepath.Dir(path), command)
	}
	if err := s.Expect.validate(c); err != nil {
		return s, fmt.Errorf("expect: %w", err)
	}
	if len(s.Args) > 0 {
		if !slices.Contains(c.Runner.Command, "{args}") {
			return s, errors.New("run.command needs an {args} argument")
		}
		for _, arg := range s.Args {
			if strings.ContainsRune(arg, 0) {
				return s, errors.New("argument contains a null byte")
			}
		}
	}
	if s.Fixture != "" {
		if !filepath.IsAbs(s.Fixture) {
			s.Fixture = filepath.Join(filepath.Dir(path), s.Fixture)
		}
		info, err := os.Stat(s.Fixture)
		if err != nil {
			return s, fmt.Errorf("fixture: %w", err)
		}
		if !info.IsDir() {
			return s, fmt.Errorf("%s: fixture must be a directory", s.Fixture)
		}
	}
	return s, nil
}

func (e Expectations) empty() bool {
	return e.Equals == nil && e.Tools == nil && e.MaxCost == nil &&
		len(e.Contains) == 0 && len(e.NotContains) == 0 && len(e.Regex) == 0 &&
		len(e.Criteria) == 0 && len(e.Checks) == 0
}

func (e Expectations) validate(c *Campaign) error {
	if len(e.Criteria) > 0 && c.Judge == nil {
		return errors.New("criteria require a judge")
	}
	if e.MaxCost != nil && (*e.MaxCost < 0 || math.IsNaN(*e.MaxCost) || math.IsInf(*e.MaxCost, 0)) {
		return errors.New("invalid max_cost")
	}
	for _, values := range [][]string{e.Contains, e.NotContains, e.Regex, e.Criteria, e.Tools} {
		for _, v := range values {
			if v == "" {
				return errors.New("empty expectation")
			}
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
