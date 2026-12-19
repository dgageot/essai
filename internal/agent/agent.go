// Package agent runs an agent command and decodes its answer.
package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"essai/internal/workspace"
)

// Placeholders that a command replaces with scenario data.
const (
	inputPlaceholder = "{input}"
	argsPlaceholder  = "{args}"
)

// Config describes a command and the format of its standard output.
type Config struct {
	Command []string    `yaml:"command"`
	Output  string      `yaml:"output"`
	Env     environment `yaml:"env"`

	// Judge only. Zero concurrency inherits the campaign limit.
	Concurrency int  `yaml:"concurrency"`
	Repeat      *int `yaml:"repeat"` // Grade the same evidence multiple times.
	Batch       bool `yaml:"batch"`  // Judge all criteria of one attempt in a single call.
}

// Rounds returns the number of judge evaluations of each answer.
func (c Config) Rounds() int {
	if c.Repeat == nil {
		return 1
	}

	return *c.Repeat
}

// Answer is what an agent reports for one input.
type Answer struct {
	Usage

	Response string `json:"response"`
	// Tools is nil when the output format does not report tool calls.
	Tools []string `json:"tools"`
}

// Usage is the cost of an answer, as reported by the agent.
type Usage struct {
	InputTokens  int64    `json:"input_tokens,omitempty"`
	OutputTokens int64    `json:"output_tokens,omitempty"`
	Cost         *float64 `json:"cost,omitempty"`
}

type decoder func(stdout string) (Answer, error)

// decoders maps each output format to its decoder.
var decoders = map[string]decoder{
	"text":         decodeText,
	"json":         decodeJSON,
	"codex":        decodeCodex,
	"docker-agent": decodeDockerAgent,
}

// costFormats are the output formats that can carry the cost of an answer.
// Plain text cannot, and Codex only reports tokens.
var costFormats = []string{"docker-agent", "json"}

// ValidateCost checks that the output format can report what an answer costs.
func (c Config) ValidateCost() error {
	if slices.Contains(costFormats, c.format()) {
		return nil
	}

	return fmt.Errorf("output %q does not report costs: use %s", c.format(), strings.Join(costFormats, " or "))
}

// Validate checks command settings without resolving environment references.
func (c Config) Validate() error {
	if err := workspace.ValidateCommand(c.Command); err != nil {
		return err
	}

	if executable := c.Command[0]; executable == inputPlaceholder || executable == argsPlaceholder {
		return errors.New("scenario data cannot be the executable")
	}

	if err := c.Env.validate(); err != nil {
		return err
	}

	if c.Concurrency < 0 {
		return errors.New("concurrency must not be negative")
	}

	if c.Rounds() < 1 {
		return errors.New("repeat must be positive")
	}

	_, err := c.decoder()
	return err
}

// AcceptsArgs reports whether the command forwards scenario arguments.
func (c Config) AcceptsArgs() bool {
	return slices.Contains(c.Command, argsPlaceholder)
}

// Run passes input and args to the command, then decodes its standard output.
func (c Config) Run(ctx context.Context, exec workspace.Exec, input string, args ...string) (Answer, error) {
	decode, err := c.decoder()
	if err != nil {
		return Answer{}, err
	}

	command, stdin := c.expand(input, args)
	command, env, err := c.Env.prepare(command)
	if err != nil {
		return Answer{}, err
	}

	stdout, err := exec(ctx, command, stdin, env...)
	if err != nil {
		return Answer{}, err
	}

	answer, err := decode(stdout)
	if err != nil {
		return Answer{}, fmt.Errorf("decode %s: %w", c.format(), err)
	}

	if err := answer.validate(); err != nil {
		return Answer{}, err
	}

	return answer, nil
}

func (c Config) format() string {
	return cmp.Or(c.Output, "text")
}

func (c Config) decoder() (decoder, error) {
	decode, ok := decoders[c.format()]
	if !ok {
		return nil, fmt.Errorf("unknown output %q", c.Output)
	}

	return decode, nil
}

// expand replaces the placeholders with scenario data. Each value stays a
// whole argument, so a prompt is never parsed as shell source. The input goes
// to standard input unless the command has an input placeholder.
func (c Config) expand(input string, args []string) (command []string, stdin string) {
	stdin = input

	for _, arg := range c.Command {
		switch arg {
		case inputPlaceholder:
			command = append(command, input)
			stdin = ""
		case argsPlaceholder:
			command = append(command, args...)
		default:
			command = append(command, arg)
		}
	}

	return command, stdin
}

// validate rejects usage that would corrupt the totals of a campaign.
func (a Answer) validate() error {
	if a.InputTokens < 0 || a.OutputTokens < 0 || (a.Cost != nil && *a.Cost < 0) {
		return errors.New("agent reported negative usage")
	}

	return nil
}

func decodeText(stdout string) (Answer, error) {
	return Answer{Response: strings.TrimSpace(stdout)}, nil
}

func decodeJSON(stdout string) (Answer, error) {
	// The pointer distinguishes an empty response from a missing one.
	var result struct {
		Usage

		Response *string  `json:"response"`
		Tools    []string `json:"tools"`
	}

	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		return Answer{}, err
	}

	if result.Response == nil {
		return Answer{}, errors.New("missing response")
	}

	return Answer{Usage: result.Usage, Response: *result.Response, Tools: result.Tools}, nil
}
