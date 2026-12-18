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
	"essai/internal/sandbox"
)

type Campaign struct {
	Agents    map[string]agent.Config `yaml:"agents"`
	Sandbox   *sandbox.Config         `yaml:"sandbox"`
	Judge     *agent.Config           `yaml:"judge"`
	Timeout   time.Duration           `yaml:"timeout"`
	Repeat    int                     `yaml:"repeat"`
	Output    string                  `yaml:"output"`
	Checks    map[string][]string     `yaml:"checks"`
	Selectors []string                `yaml:"scenarios"`
	Scenarios []Scenario              `yaml:"-"`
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
	resolveSandbox(dir, c.Sandbox)
	for _, a := range c.Agents {
		resolveSandbox(dir, a.Sandbox)
		resolveCommand(dir, a.Command)
	}
	if c.Judge != nil {
		resolveSandbox(dir, c.Judge.Sandbox)
		resolveCommand(dir, c.Judge.Command)
	}
	for _, command := range c.Checks {
		resolveCommand(dir, command)
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	if err := c.loadScenarios(dir); err != nil {
		return nil, err
	}
	return &c, nil
}

func resolveSandbox(dir string, box *sandbox.Config) {
	if box != nil {
		resolveCommand(dir, box.Create)
		resolveCommand(dir, box.Exec)
		resolveCommand(dir, box.Remove)
	}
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
	for name, command := range c.Checks {
		if strings.TrimSpace(name) == "" {
			return errors.New("empty check name")
		}
		if err := sandbox.ValidateCommand(command); err != nil {
			return fmt.Errorf("check %q: %w", name, err)
		}
	}
	if len(c.Agents) == 0 {
		return errors.New("at least one agent is required")
	}
	for name, a := range c.Agents {
		if strings.TrimSpace(name) == "" {
			return errors.New("empty agent name")
		}
		if err := a.Validate(); err != nil {
			return fmt.Errorf("agent %q: %w", name, err)
		}
	}
	if c.Sandbox != nil {
		if err := c.Sandbox.Validate(); err != nil {
			return fmt.Errorf("sandbox: %w", err)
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
	data, err := os.ReadFile(path)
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
