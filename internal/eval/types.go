package eval

import (
	"io/fs"
	"time"

	"essai/internal/agent"
	"essai/internal/workspace"
)

// Configuration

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

	source []byte // Original YAML, saved verbatim with the run.
}

// Plan counts the work for all selected scenarios, before limits or replay.
type Plan struct {
	Attempts      int
	FixtureCopies int
	CommandChecks int
	JudgeCalls    int
}

// Limits stop new work. Duration also cancels active commands.
// Cost adds up what the agent and the judge report, so both must report it.
type Limits struct {
	Duration time.Duration `yaml:"duration"`
	Cost     float64       `yaml:"cost"`
	Errors   int           `yaml:"errors"`
	Rate     float64       `yaml:"rate"`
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

// Report formats.
const (
	OutputText     = "text"
	OutputJSON     = "json"
	OutputJSONL    = "jsonl"
	OutputJUnit    = "junit"
	OutputMarkdown = "markdown"
)

// Scenario is one task: what to ask, the files to start from, and what to
// expect. It can run in any campaign.
type Scenario struct {
	Path    string       `yaml:"-"`
	Tags    []string     `yaml:"tags"`
	Name    string       `yaml:"name"`
	Input   string       `yaml:"input"`
	Args    []string     `yaml:"args"`
	Fixture Fixture      `yaml:"fixture"`
	Expect  Expectations `yaml:"expect"`

	yamlHash  string
	fixtureFS fs.FS // nil for an empty workspace.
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

// Fixture is the directory of initial files of a scenario. It is empty when
// the scenario starts in an empty workspace.
//
// A scenario names its fixture relative to its own file. Each attempt works on
// its own copy, so that an agent can change the files freely.
type Fixture string

// Execution

// Options lets streaming callers avoid retaining the full report. Replay supplies
// previously completed logical attempts, excluding slots selected for retry.
type Options struct {
	// Exec overrides local execution for all commands, including hooks and
	// judges. Concurrent attempts may call it simultaneously.
	Exec    workspace.Exec
	Replay  func(func(Result) error) error
	OnEvent func(Event) error
	Collect bool
	Live    bool
}

// Event describes a phase transition, completion or refresh. Events are delivered serially. Only a done event carries a result.
type Event struct {
	Key

	Phase  Phase
	Time   time.Time
	Result *Result
	Reused bool // A saved result replayed before scheduling new attempts.
}

// Key identifies one logical attempt, including across retries.
type Key struct {
	Scenario string `json:"scenario"`
	Attempt  int    `json:"attempt"`
}

// Phase identifies a step in the lifecycle of an attempt.
type Phase string

const (
	PhaseFixture   Phase = "fixture"
	PhaseSetup     Phase = "setup"
	PhaseRun       Phase = "run"
	PhaseChecks    Phase = "checks"
	PhaseJudgeWait Phase = "judge_wait"
	PhaseJudge     Phase = "judge"
	PhaseTeardown  Phase = "teardown"
	PhaseDone      Phase = "done"
)

// Results

// Result keeps the original error text as well as machine-readable failures.
type Result struct {
	Evidence

	Scenario    string          `json:"scenario"`
	Attempt     int             `json:"attempt"`
	Started     time.Time       `json:"started_at"`
	DurationMS  int64           `json:"duration_ms"`
	Timings     map[Phase]int64 `json:"timings_ms"`
	Checks      []Check         `json:"checks,omitempty"`
	Status      Status          `json:"status"`
	Error       string          `json:"error,omitempty"`
	Problems    []Problem       `json:"problems,omitempty"`
	Interrupted bool            `json:"interrupted,omitempty"`
	JudgeCalls  int             `json:"judge_calls"`
	JudgeUsage  agent.Usage     `json:"judge_usage"`

	// unpriced is set when the agent or the judge answered without a cost.
	unpriced bool
}

// Status distinguishes failed expectations from execution errors.
type Status string

const (
	StatusPass  Status = "pass"
	StatusFail  Status = "fail"
	StatusError Status = "error"
)

// Problem describes an execution error and the phase in which it occurred.
type Problem struct {
	Phase   Phase  `json:"phase"`
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

// Evidence is what the checks and the judge know about an attempt.
type Evidence struct {
	agent.Answer

	Input string   `json:"input"`
	Args  []string `json:"args,omitempty"`
}

// Check is the verdict on one expectation.
type Check struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	Reason string `json:"reason,omitempty"`
	// F1 compares the expected and actual tool calls.
	F1 *float64 `json:"f1,omitempty"`
	// Error explains why the check could not run. It is not a failed expectation.
	Error string `json:"error,omitempty"`
	// Judgments contains every round, including the first, when repeated.
	Judgments []Judgment `json:"judgments,omitempty"`
}

// Judgment is one independent grading of the same answer and criterion.
type Judgment struct {
	Passed bool   `json:"passed"`
	Reason string `json:"reason,omitempty"`
	Error  string `json:"error,omitempty"`
}

// Reports

// Report combines a campaign summary with any collected results.
type Report struct {
	Results []Result `json:"results"`
	Summary Summary  `json:"summary"`
}

// Summary aggregates logical attempts. An interrupted run never counts as a pass.
type Summary struct {
	Reused            int               `json:"reused"`
	Planned           int               `json:"planned"`
	Runs              int               `json:"runs"`
	Passed            int               `json:"passed"`
	Failed            int               `json:"failed"`
	Errors            int               `json:"errors"`
	Interrupted       int               `json:"interrupted"`
	NotStarted        int               `json:"not_started"`
	Complete          bool              `json:"complete"`
	StopReason        string            `json:"stop_reason,omitempty"`
	ErrorGroups       map[string]int    `json:"error_groups,omitempty"`
	Scenarios         []ScenarioSummary `json:"scenarios"`
	Flaky             int               `json:"flaky"`
	Inconclusive      int               `json:"inconclusive"`
	Checks            int               `json:"checks"`
	ChecksPassed      int               `json:"checks_passed"`
	Criteria          int               `json:"criteria"`
	CriteriaPassed    int               `json:"criteria_passed"`
	ReportedCost      *float64          `json:"reported_cost,omitempty"`
	TotalCost         *float64          `json:"total_reported_cost,omitempty"`
	MeanToolF1        *float64          `json:"mean_tool_f1,omitempty"`
	InputTokens       int64             `json:"input_tokens"`
	OutputTokens      int64             `json:"output_tokens"`
	JudgeUsage        agent.Usage       `json:"judge_usage"`
	JudgeCalls        int               `json:"judge_calls"`
	JudgeUnanimous    int               `json:"judge_unanimous,omitempty"`
	JudgeSplit        int               `json:"judge_split,omitempty"`
	JudgeInconclusive int               `json:"judge_inconclusive,omitempty"`
	K                 int               `json:"k"`
	PassAtK           float64           `json:"pass_at_k"`
	PassAllK          float64           `json:"pass_all_k"`
	WallMS            int64             `json:"wall_ms"`
	MedianMS          int64             `json:"median_ms"`
	P95MS             int64             `json:"p95_ms"`
	PerMinute         float64           `json:"attempts_per_minute"`
}

// ScenarioStatus describes the combined outcome of a scenario's attempts.
type ScenarioStatus string

const (
	ScenarioPassed       ScenarioStatus = "passed"
	ScenarioFailed       ScenarioStatus = "failed"
	ScenarioFlaky        ScenarioStatus = "flaky"
	ScenarioInconclusive ScenarioStatus = "inconclusive"
	ScenarioInterrupted  ScenarioStatus = "interrupted"
)

// ScenarioSummary groups repetitions without treating infrastructure errors as flakiness.
type ScenarioSummary struct {
	Name          string         `json:"name"`
	Status        ScenarioStatus `json:"status"`
	Runs          int            `json:"runs"`
	Passed        int            `json:"passed"`
	Failed        int            `json:"failed"`
	Errors        int            `json:"errors"`
	Interrupted   int            `json:"interrupted"`
	Failures      map[string]int `json:"failures,omitempty"`
	Disagreements map[string]int `json:"judge_disagreements,omitempty"`
}
