package agent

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

// environment holds the original YAML values, never the resolved credentials.
type environment map[string]string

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
