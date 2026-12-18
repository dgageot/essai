package eval

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"

	"essai/internal/agent"
	"essai/internal/workspace"
)

type Campaign struct {
	Setup       [][]string    `yaml:"setup"`
	Runner      agent.Config  `yaml:"run"`
	Teardown    [][]string    `yaml:"teardown"`
	CheckPrefix []string      `yaml:"check_prefix"`
	Judge       *agent.Config `yaml:"judge"`
	Timeout     time.Duration `yaml:"timeout"`
	Repeat      int           `yaml:"repeat"`
	Output      string        `yaml:"output"`
	Selectors   []string      `yaml:"scenarios"`
	Scenarios   []Scenario    `yaml:"-"`
}

func Load(path string) (*Campaign, error) {
	var c Campaign
	if err := readYAML(path, &c); err != nil {
		return nil, fmt.Errorf("campaign %s: %w", path, err)
	}
	dir, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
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
	if err := c.validate(); err != nil {
		return nil, err
	}
	if err := c.loadScenarios(dir); err != nil {
		return nil, err
	}
	return &c, nil
}

// Resolve paths before moving into a fresh workspace. Do not rewrite script bodies.
func resolveCommand(dir string, args []string) {
	for i, arg := range args {
		if path, ok := strings.CutPrefix(arg, "{config_dir}/"); ok {
			args[i] = filepath.Join(dir, path)
		}
	}
}

func (c *Campaign) validate() error {
	c.Timeout = cmp.Or(c.Timeout, 5*time.Minute)
	c.Repeat = cmp.Or(c.Repeat, 1)
	c.Output = cmp.Or(c.Output, "text")
	if c.Timeout < 0 || c.Repeat < 0 {
		return errors.New("timeout and repeat must be positive")
	}
	if c.Output != "text" && c.Output != "json" {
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
	for i, command := range c.Setup {
		if err := workspace.ValidateCommand(command); err != nil {
			return fmt.Errorf("setup step %d: %w", i+1, err)
		}
	}
	for i, command := range c.Teardown {
		if err := workspace.ValidateCommand(command); err != nil {
			return fmt.Errorf("teardown step %d: %w", i+1, err)
		}
	}
	if c.Judge != nil {
		if err := c.Judge.Validate(); err != nil {
			return fmt.Errorf("judge: %w", err)
		}
	}
	return nil
}

func readYAML(path string, dest any) error {
	data, err := os.ReadFile(path) //nolint:gosec // G304: campaigns and scenarios are user-selected files.
	if err != nil {
		return err
	}
	return yaml.Load(data, dest, yaml.WithKnownFields())
}

func (c *Campaign) loadScenarios(dir string) error {
	seen := map[string]bool{}
	names := map[string]string{}
	for _, selector := range c.Selectors {
		if strings.TrimSpace(selector) == "" {
			return errors.New("empty scenario selector")
		}
		pattern := selector
		if !filepath.IsAbs(pattern) {
			pattern = filepath.Join(dir, pattern)
		}
		matches, err := filepath.Glob(pattern)
		if err != nil {
			return fmt.Errorf("scenario pattern %q: %w", selector, err)
		}
		if len(matches) == 0 {
			return fmt.Errorf("no scenarios match %q", selector)
		}
		// Keep selector order and run overlapping matches only once.
		for _, path := range matches {
			if seen[path] {
				continue
			}
			seen[path] = true
			s, err := loadScenario(path, c)
			if err != nil {
				return fmt.Errorf("scenario %s: %w", path, err)
			}
			if previous, ok := names[s.Name]; ok {
				return fmt.Errorf("duplicate scenario %q in %s and %s", s.Name, previous, path)
			}
			names[s.Name] = path
			c.Scenarios = append(c.Scenarios, s)
		}
	}
	return nil
}
