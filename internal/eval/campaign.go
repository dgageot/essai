// Package eval loads campaigns, runs their scenarios, and scores the answers.
//
// It has one type per kind of input: [Campaign], [Scenario], and [Fixture].
package eval

import (
	"cmp"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"essai/internal/agent"
	"essai/internal/workspace"
)

// Report formats.
const (
	OutputText = "text"
	OutputJSON = "json"
)

const defaultTimeout = 5 * time.Minute

// Campaign is one way to run a set of scenarios: which scenarios, with which
// commands, and how to judge the answers. Scenarios never say how they run.
type Campaign struct {
	Setup       [][]string    `yaml:"setup"`
	Runner      agent.Config  `yaml:"run"`
	Teardown    [][]string    `yaml:"teardown"`
	CheckPrefix []string      `yaml:"check_prefix"`
	Judge       *agent.Config `yaml:"judge"`
	Timeout     time.Duration `yaml:"timeout"`
	Repeat      int           `yaml:"repeat"`
	Output      string        `yaml:"output"`

	// Selectors are scenario files or glob patterns, relative to the campaign.
	Selectors []string `yaml:"scenarios"`
	// Scenarios are the selected scenarios, in the order of the selectors.
	Scenarios []Scenario `yaml:"-"`
}

// Load reads a campaign and the scenarios that it selects.
// It validates everything, so that a campaign fails before it runs any command.
func Load(path string) (*Campaign, error) {
	var c Campaign
	if err := readYAML(path, &c); err != nil {
		return nil, fmt.Errorf("campaign %s: %w", path, err)
	}
	dir, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	c.setDefaults()
	c.resolveCommands(dir)
	if err := c.validate(); err != nil {
		return nil, err
	}
	if err := c.loadScenarios(dir); err != nil {
		return nil, err
	}
	return &c, nil
}

func (c *Campaign) setDefaults() {
	c.Timeout = cmp.Or(c.Timeout, defaultTimeout)
	c.Repeat = cmp.Or(c.Repeat, 1)
	c.Output = cmp.Or(c.Output, OutputText)
}

func (c *Campaign) resolveCommands(dir string) {
	resolveCommand(dir, c.Runner.Command)
	resolveCommand(dir, c.CheckPrefix)
	for _, command := range c.Setup {
		resolveCommand(dir, command)
	}
	for _, command := range c.Teardown {
		resolveCommand(dir, command)
	}
	if c.Judge != nil {
		resolveCommand(dir, c.Judge.Command)
	}
}

func (c *Campaign) validate() error {
	if c.Timeout < 0 || c.Repeat < 0 {
		return errors.New("timeout and repeat must be positive")
	}
	if c.Output != OutputText && c.Output != OutputJSON {
		return fmt.Errorf("unknown output %q", c.Output)
	}
	if len(c.Selectors) == 0 {
		return errors.New("at least one scenario is required")
	}
	if err := c.Runner.Validate(); err != nil {
		return fmt.Errorf("run: %w", err)
	}
	if c.CheckPrefix != nil {
		if err := workspace.ValidateCommand(c.CheckPrefix); err != nil {
			return fmt.Errorf("check_prefix: %w", err)
		}
	}
	if err := validateSteps("setup", c.Setup); err != nil {
		return err
	}
	if err := validateSteps("teardown", c.Teardown); err != nil {
		return err
	}
	if c.Judge != nil {
		if err := c.Judge.Validate(); err != nil {
			return fmt.Errorf("judge: %w", err)
		}
	}
	return nil
}

func validateSteps(phase string, steps [][]string) error {
	for i, command := range steps {
		if err := workspace.ValidateCommand(command); err != nil {
			return fmt.Errorf("%s step %d: %w", phase, i+1, err)
		}
	}
	return nil
}

// loadScenarios keeps the order of the selectors and loads each file once,
// even when several selectors match it.
func (c *Campaign) loadScenarios(dir string) error {
	loaded := map[string]bool{}  // By file.
	files := map[string]string{} // By scenario name.
	for _, selector := range c.Selectors {
		matches, err := scenarioFiles(dir, selector)
		if err != nil {
			return err
		}
		for _, path := range matches {
			if loaded[path] {
				continue
			}
			loaded[path] = true

			s, err := loadScenario(path, c)
			if err != nil {
				return fmt.Errorf("scenario %s: %w", path, err)
			}
			if previous, ok := files[s.Name]; ok {
				return fmt.Errorf("duplicate scenario %q in %s and %s", s.Name, previous, path)
			}
			files[s.Name] = path
			c.Scenarios = append(c.Scenarios, s)
		}
	}
	return nil
}

// scenarioFiles returns the files that a selector matches.
func scenarioFiles(dir, selector string) ([]string, error) {
	if strings.TrimSpace(selector) == "" {
		return nil, errors.New("empty scenario selector")
	}
	matches, err := filepath.Glob(resolvePath(dir, selector))
	if err != nil {
		return nil, fmt.Errorf("scenario pattern %q: %w", selector, err)
	}
	if len(matches) == 0 {
		return nil, fmt.Errorf("no scenarios match %q", selector)
	}
	return matches, nil
}
