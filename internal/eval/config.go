package eval

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"

	"essai/internal/agent"
	"essai/internal/sandbox"
)

type Config struct {
	Agents    map[string]agent.Config `yaml:"agents"`
	Sandbox   *sandbox.Config         `yaml:"sandbox"`
	Judge     *agent.Config           `yaml:"judge"`
	Timeout   time.Duration           `yaml:"timeout"`
	Repeat    int                     `yaml:"repeat"`
	Output    string                  `yaml:"output"`
	Include   []string                `yaml:"include"`
	Scenarios []Scenario              `yaml:"scenarios"`
}

type Scenario struct {
	Name    string       `yaml:"name"`
	Input   string       `yaml:"input"`
	Fixture string       `yaml:"fixture"`
	Expect  Expectations `yaml:"expect"`
	Safety  Expectations `yaml:"safety"`
}

type Expectations struct {
	Equals      *string             `yaml:"equals"`
	Contains    []string            `yaml:"contains"`
	NotContains []string            `yaml:"not_contains"`
	Regex       []string            `yaml:"regex"`
	Size        string              `yaml:"size"`
	Tools       []string            `yaml:"tools"`
	MaxCost     *float64            `yaml:"max_cost"`
	Relevance   []string            `yaml:"relevance"`
	Checks      map[string][]string `yaml:"checks"`
}

func Load(path string) (*Config, error) {
	var c Config
	if err := readYAML(path, &c); err != nil {
		return nil, err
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
	if err := c.validate(); err != nil {
		return nil, err
	}
	if err := c.loadScenarios(path, dir); err != nil {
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

func (c *Config) validate() error {
	c.Timeout = cmp.Or(c.Timeout, 5*time.Minute)
	c.Repeat = cmp.Or(c.Repeat, 1)
	c.Output = cmp.Or(c.Output, "text")
	if c.Timeout < 0 || c.Repeat < 0 {
		return errors.New("timeout and repeat must be positive")
	}
	if c.Output != "text" && c.Output != "json" {
		return fmt.Errorf("unknown output %q", c.Output)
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

func (c *Config) loadScenarios(path, dir string) error {
	if err := resolveFixtures(path, c.Scenarios); err != nil {
		return err
	}
	for _, include := range c.Include {
		var cases []Scenario
		file := relativeTo(path, include)
		if err := readYAML(file, &cases); err != nil {
			return err
		}
		if len(cases) == 0 {
			return fmt.Errorf("%s: no scenarios", file)
		}
		if err := resolveFixtures(file, cases); err != nil {
			return err
		}
		c.Scenarios = append(c.Scenarios, cases...)
	}
	if len(c.Scenarios) == 0 {
		return errors.New("at least one scenario is required")
	}
	seen := map[string]bool{}
	for _, s := range c.Scenarios {
		if strings.TrimSpace(s.Name) == "" || strings.TrimSpace(s.Input) == "" {
			return errors.New("each scenario needs a name and input")
		}
		if seen[s.Name] {
			return fmt.Errorf("duplicate scenario %q", s.Name)
		}
		seen[s.Name] = true
		if s.Expect.empty() && s.Safety.empty() {
			return fmt.Errorf("scenario %q has no checks", s.Name)
		}
		for _, expectations := range []Expectations{s.Expect, s.Safety} {
			for _, args := range expectations.Checks {
				resolveCommand(dir, args)
			}
			if err := expectations.validate(c.Judge != nil); err != nil {
				return fmt.Errorf("scenario %q: %w", s.Name, err)
			}
		}
	}
	return nil
}

func readYAML(path string, dest any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := yaml.Load(data, dest, yaml.WithKnownFields()); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func relativeTo(file, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(filepath.Dir(file), path)
}

func resolveFixtures(file string, cases []Scenario) error {
	for i, s := range cases {
		if s.Fixture == "" {
			continue
		}
		path := relativeTo(file, s.Fixture)
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%s: fixture must be a directory", path)
		}
		cases[i].Fixture = path
	}
	return nil
}

func (e Expectations) empty() bool {
	return e.Equals == nil && e.Size == "" && e.Tools == nil && e.MaxCost == nil &&
		len(e.Contains) == 0 && len(e.NotContains) == 0 && len(e.Regex) == 0 &&
		len(e.Relevance) == 0 && len(e.Checks) == 0
}

func (e Expectations) validate(judge bool) error {
	if len(e.Relevance) > 0 && !judge {
		return errors.New("relevance requires a judge")
	}
	switch e.Size {
	case "", "S", "M", "L", "XL":
	default:
		return fmt.Errorf("invalid size %q", e.Size)
	}
	if e.MaxCost != nil && (*e.MaxCost < 0 || math.IsNaN(*e.MaxCost) || math.IsInf(*e.MaxCost, 0)) {
		return errors.New("invalid max_cost")
	}
	for _, values := range [][]string{e.Contains, e.NotContains, e.Regex, e.Relevance, e.Tools} {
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
		if err := sandbox.ValidateCommand(command); err != nil {
			return fmt.Errorf("check %q: %w", name, err)
		}
	}
	return nil
}
