package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"essai/internal/sandbox"
)

type Config struct {
	Command []string        `yaml:"command"`
	Output  string          `yaml:"output"`
	Sandbox *sandbox.Config `yaml:"sandbox"`
}

type Answer struct {
	Response string   `json:"response"`
	Tools    []string `json:"tools"`
	Usage
}

type Usage struct {
	InputTokens  int64    `json:"input_tokens,omitempty"`
	OutputTokens int64    `json:"output_tokens,omitempty"`
	Cost         *float64 `json:"cost,omitempty"`
}

type Agent interface {
	Run(context.Context, sandbox.Exec, string, ...string) (Answer, error)
}

type decoder func(string) (Answer, error)

var formats = map[string]decoder{
	"text":         func(s string) (Answer, error) { return Answer{Response: strings.TrimSpace(s)}, nil },
	"json":         decodeJSON,
	"codex":        decodeCodex,
	"docker-agent": decodeDockerAgent,
}

func (c Config) Environment(fallback *sandbox.Config) sandbox.Config {
	if box := cmp.Or(c.Sandbox, fallback); box != nil {
		return *box
	}
	return sandbox.Config{}
}

func (c Config) Validate() error {
	if c.Sandbox != nil {
		if err := c.Sandbox.Validate(); err != nil {
			return fmt.Errorf("sandbox: %w", err)
		}
	}
	if err := sandbox.ValidateCommand(c.Command); err != nil {
		return err
	}
	if c.Command[0] == "{input}" || c.Command[0] == "{args}" {
		return errors.New("scenario data cannot be the executable")
	}
	if formats[cmp.Or(c.Output, "text")] == nil {
		return fmt.Errorf("unknown output %q", c.Output)
	}
	return nil
}

func (c Config) Run(ctx context.Context, exec sandbox.Exec, input string, extra ...string) (Answer, error) {
	// Only substitute whole arguments. Never paste a prompt into shell source.
	var args []string
	stdin := input
	for _, arg := range c.Command {
		switch arg {
		case "{input}":
			args = append(args, input)
			stdin = ""
		case "{args}":
			args = append(args, extra...)
		default:
			args = append(args, arg)
		}
	}
	stdout, err := exec(ctx, args, stdin)
	if err != nil {
		return Answer{}, err
	}
	answer, err := formats[cmp.Or(c.Output, "text")](stdout)
	if err != nil {
		return Answer{}, fmt.Errorf("decode %s: %w", c.Output, err)
	}
	if answer.InputTokens < 0 || answer.OutputTokens < 0 || (answer.Cost != nil && *answer.Cost < 0) {
		return Answer{}, errors.New("agent reported negative usage")
	}
	return answer, nil
}

func decodeJSON(s string) (Answer, error) {
	var result struct {
		Response *string  `json:"response"`
		Tools    []string `json:"tools"`
		Usage
	}
	if err := json.Unmarshal([]byte(s), &result); err != nil {
		return Answer{}, err
	}
	if result.Response == nil {
		return Answer{}, errors.New("missing response")
	}
	return Answer{Response: *result.Response, Tools: result.Tools, Usage: result.Usage}, nil
}
