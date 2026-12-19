// Package eval loads campaigns, runs their scenarios, and scores the answers.
//
// It has one type per kind of input: [Campaign], [Scenario], and [Fixture].
package eval

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/bmatcuk/doublestar/v4"

	"essai/internal/agent"
	"essai/internal/workspace"
)

// Report formats.
const (
	OutputText     = "text"
	OutputJSON     = "json"
	OutputJSONL    = "jsonl"
	OutputJUnit    = "junit"
	OutputMarkdown = "markdown"
)

// DefaultResults is relative to the working directory, not to a YAML file.
const DefaultResults = ".essai/results"

const defaultTimeout = 5 * time.Minute

// Campaign is one way to run a set of scenarios: which scenarios, with which
// commands, and how to judge the answers. Scenarios never say how they run.
type Campaign struct {
	Path        string     `yaml:"-"`
	Overrides   Overrides  `yaml:"-"`
	Concurrency int        `yaml:"concurrency"`
	Before      [][]string `yaml:"before"`
	After       [][]string `yaml:"after"`
	Results     string     `yaml:"results"`
	Limits      Limits     `yaml:"limits"`
	Exclude     []string   `yaml:"exclude"`
	Tags        struct {
		Include []string `yaml:"include"`
		Exclude []string `yaml:"exclude"`
	} `yaml:"tags"`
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

// Limits stop new work. Duration also cancels active commands.
// Cost adds up what the agent and the judge report, so both must report it.
type Limits struct {
	Duration time.Duration `yaml:"duration"`
	Cost     float64       `yaml:"cost"`
	Errors   int           `yaml:"errors"`
	Rate     float64       `yaml:"rate"`
}

// Load reads a campaign and the scenarios that it selects.
// It validates everything, so that a campaign fails before it runs any command.
func Load(path string) (*Campaign, error) {
	return LoadWithOverrides(path, Overrides{})
}

// Overrides records how a CLI invocation narrowed or changed the campaign.
// Save it with the run so recovery can reconstruct exactly the same plan.
type Overrides struct {
	Tags        []string `json:"tags,omitempty"`
	Case        string   `json:"case,omitempty"` // Older saved runs selected a single name.
	Cases       []string `json:"cases,omitempty"`
	JudgeRepeat int      `json:"judge_repeat,omitempty"`
	Repeat      int      `json:"repeat,omitempty"`
	Concurrency int      `json:"concurrency,omitempty"`
	Output      string   `json:"output,omitempty"`
}

func LoadWithOverrides(path string, o Overrides) (*Campaign, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}

	results, err := filepath.Abs(DefaultResults)
	if err != nil {
		return nil, err
	}

	return load(func(dir string) (fs.FS, error) { return os.DirFS(dir), nil }, abs, results, o)
}

// LoadFS reads a campaign, its scenarios and fixtures from fsys, using its
// root as the working directory. Only fixtures are copied to the host. Use
// Load for commands that access {config_dir} or for persistent runs.
func LoadFS(fsys fs.FS, name string) (*Campaign, error) {
	path, err := filepath.Localize(name)
	if err != nil {
		return nil, err
	}

	return load(func(dir string) (fs.FS, error) {
		return fs.Sub(fsys, filepath.ToSlash(dir))
	}, path, DefaultResults, Overrides{})
}

// Open directories rather than rooting all inputs at the campaign: selectors
// and fixtures can refer to sibling directories or absolute paths on disk.
type openDir func(dir string) (fs.FS, error)

func load(open openDir, path, results string, o Overrides) (*Campaign, error) {
	c := Campaign{Concurrency: 1}
	if err := open.readYAML(path, &c); err != nil {
		return nil, fmt.Errorf("campaign %s: %w", path, err)
	}

	dir := filepath.Dir(path)
	c.Path = path

	if c.Results == "" {
		c.Results = results
	} else {
		c.Results = resolvePath(dir, c.Results)
	}

	c.setDefaults()
	c.resolveCommands(dir)

	if err := c.validate(); err != nil {
		return nil, err
	}

	if err := c.loadScenarios(open, dir); err != nil {
		return nil, err
	}

	// Validate the entire YAML campaign before applying CLI filters.
	if o.Case != "" {
		o.Cases = []string{o.Case}
		o.Case = ""
	}

	c.Overrides = o
	c.Repeat = cmp.Or(o.Repeat, c.Repeat)
	c.Concurrency = cmp.Or(o.Concurrency, c.Concurrency)
	c.Output = cmp.Or(o.Output, c.Output)

	if o.JudgeRepeat != 0 {
		if c.Judge == nil || o.JudgeRepeat < 1 {
			return nil, errors.New("--judge-repeat requires a judge and a positive count")
		}

		c.Judge.Repeat = new(o.JudgeRepeat)
	}

	if err := c.validateRunOptions(); err != nil {
		return nil, err
	}

	c.Scenarios = slices.DeleteFunc(c.Scenarios, func(s Scenario) bool {
		if len(o.Cases) > 0 && !slices.Contains(o.Cases, s.Name) {
			return true
		}

		return len(o.Tags) > 0 && !slices.ContainsFunc(o.Tags, func(tag string) bool { return slices.Contains(s.Tags, tag) })
	})

	if len(c.Scenarios) == 0 {
		return nil, errors.New("no scenarios selected")
	}

	for _, name := range o.Cases {
		if !slices.ContainsFunc(c.Scenarios, func(s Scenario) bool { return s.Name == name }) {
			return nil, fmt.Errorf("no selected scenario named %q", name)
		}
	}

	if c.Repeat > math.MaxInt/len(c.Scenarios) {
		return nil, errors.New("too many attempts")
	}

	if c.Judge != nil {
		calls := c.judgeCallsPerRound()
		if o.JudgeRepeat > 0 && calls == 0 {
			return nil, errors.New("--judge-repeat requires selected scenarios with criteria")
		}

		if calls > math.MaxInt/c.Repeat/c.Judge.Rounds() {
			return nil, errors.New("too many judge calls")
		}
	}

	return &c, nil
}

func (c *Campaign) judgeCallsPerRound() int {
	calls := 0

	for _, s := range c.Scenarios {
		n := len(s.Expect.Criteria)
		if c.Judge.Batch && n > 0 {
			n = 1
		}

		calls += n
	}

	return calls
}

// PlannedJudgeCalls includes both attempts and repeated judgments.
func (c *Campaign) PlannedJudgeCalls() int {
	if c.Judge == nil {
		return 0
	}

	return c.judgeCallsPerRound() * c.Repeat * c.Judge.Rounds()
}

func (c *Campaign) setDefaults() {
	c.Timeout = cmp.Or(c.Timeout, defaultTimeout)
	c.Repeat = cmp.Or(c.Repeat, 1)
	c.Output = cmp.Or(c.Output, OutputText)
}

func (c *Campaign) resolveCommands(dir string) {
	resolveCommand(dir, c.Runner.Command)
	resolveCommand(dir, c.CheckPrefix)

	for _, steps := range [][][]string{c.Before, c.Setup, c.Teardown, c.After} {
		for _, command := range steps {
			resolveCommand(dir, command)
		}
	}

	if c.Judge != nil {
		resolveCommand(dir, c.Judge.Command)
	}
}

func (c *Campaign) validateRunOptions() error {
	if c.Timeout < 0 || c.Repeat < 0 {
		return errors.New("timeout and repeat must be positive")
	}

	if c.Concurrency < 1 {
		return errors.New("concurrency must be positive")
	}

	switch c.Output {
	case OutputText, OutputJSON, OutputJSONL, OutputJUnit, OutputMarkdown:
	default:
		return fmt.Errorf("unknown output %q", c.Output)
	}

	return nil
}

func (c *Campaign) validate() error {
	if err := c.validateRunOptions(); err != nil {
		return err
	}

	if c.Runner.Repeat != nil {
		return errors.New("run: set repeat on the campaign, not on run")
	}

	if c.Runner.Batch || c.Runner.Concurrency != 0 {
		return errors.New("run: set concurrency on the campaign; batch is judge-only")
	}

	if c.Limits.Duration < 0 || c.Limits.Errors < 0 {
		return errors.New("limits must be nonnegative")
	}

	for _, value := range []float64{c.Limits.Cost, c.Limits.Rate} {
		if value < 0 || math.IsNaN(value) || math.IsInf(value, 0) {
			return errors.New("limits must be finite and nonnegative")
		}
	}

	for _, pattern := range c.Exclude {
		if strings.TrimSpace(pattern) == "" || !doublestar.ValidatePathPattern(pattern) {
			return fmt.Errorf("invalid exclusion %q", pattern)
		}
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

	if err := validateSteps("before", c.Before); err != nil {
		return err
	}

	if err := validateSteps("after", c.After); err != nil {
		return err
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

	return c.validateCostLimit()
}

// validateCostLimit rejects a cost limit that could never see the spending,
// because that would be false comfort.
func (c *Campaign) validateCostLimit() error {
	if c.Limits.Cost == 0 {
		return nil
	}

	if err := c.Runner.ValidateCost(); err != nil {
		return fmt.Errorf("limits.cost: run: %w", err)
	}

	if c.Judge == nil {
		return nil
	}

	if err := c.Judge.ValidateCost(); err != nil {
		return fmt.Errorf("limits.cost: judge: %w", err)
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
func (c *Campaign) loadScenarios(open openDir, dir string) error {
	loaded := map[string]bool{}  // By file.
	files := map[string]string{} // By scenario name.

	for _, selector := range c.Selectors {
		matches, err := open.scenarioFiles(dir, selector)
		if err != nil {
			return err
		}

		for _, path := range matches {
			if loaded[path] || c.excluded(open, dir, path) {
				continue
			}

			loaded[path] = true

			s, err := open.loadScenario(path)
			if err != nil {
				return fmt.Errorf("scenario %s: %w", path, err)
			}

			if !c.selected(s.Tags) {
				continue
			}

			if err := s.validate(c.Runner, c.Judge != nil); err != nil {
				return fmt.Errorf("scenario %s: %w", path, err)
			}

			if s.Fixture != "" {
				s.fixtureFS, err = open.fixture(s.Fixture)
				if err != nil {
					return fmt.Errorf("scenario %s: %w", path, err)
				}

				rel, err := filepath.Rel(string(s.Fixture), c.Results)
				if err == nil && filepath.IsLocal(rel) {
					return fmt.Errorf("results directory cannot be inside fixture %s", s.Fixture)
				}
			}

			s.Path = path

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
func (open openDir) scenarioFiles(dir, selector string) ([]string, error) {
	if strings.TrimSpace(selector) == "" {
		return nil, errors.New("empty scenario selector")
	}

	root, pattern := splitPattern(dir, selector)
	fsys, err := open(root)
	if err != nil {
		return nil, fmt.Errorf("scenario pattern %q: %w", selector, err)
	}

	matches, err := doublestar.Glob(fsys, pattern, doublestar.WithFilesOnly(), doublestar.WithNoFollow())
	if err != nil {
		return nil, fmt.Errorf("scenario pattern %q: %w", selector, err)
	}

	if len(matches) == 0 {
		return nil, fmt.Errorf("no scenarios match %q", selector)
	}

	for i, match := range matches {
		matches[i] = filepath.Join(root, filepath.FromSlash(match))
	}

	slices.Sort(matches)
	return matches, nil
}

func (c *Campaign) excluded(open openDir, dir, path string) bool {
	// A recursive selector must not pick up campaign.yaml from prior runs.
	if filepath.Base(path) == "campaign.yaml" && filepath.Dir(filepath.Dir(path)) == c.Results {
		if dirFS, err := open(filepath.Dir(path)); err == nil {
			if _, err := fs.Stat(dirFS, "metadata.json"); err == nil {
				return true
			}
		}
	}

	for _, exclusion := range c.Exclude {
		root, pattern := splitPattern(dir, exclusion)
		rel, err := filepath.Rel(root, path)
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}

		if match, _ := doublestar.Match(pattern, filepath.ToSlash(rel)); match {
			return true
		}
	}

	return false
}

// splitPattern separates the directories that lead a pattern from the rest of
// it and resolves them against the directory of the campaign. Only the rest is
// matched as a pattern. The directory of the campaign is thus taken literally,
// whatever its name contains, and a pattern can start with "..".
func splitPattern(dir, pattern string) (root, rest string) {
	base, rest := doublestar.SplitPattern(filepath.ToSlash(filepath.Clean(pattern)))
	return resolvePath(dir, filepath.FromSlash(base)), rest
}

func (c *Campaign) selected(tags []string) bool {
	include := len(c.Tags.Include) == 0

	for _, tag := range tags {
		if slices.Contains(c.Tags.Exclude, tag) {
			return false
		}

		include = include || slices.Contains(c.Tags.Include, tag)
	}

	return include
}
