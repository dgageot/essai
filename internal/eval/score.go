package eval

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"essai/internal/agent"
	"essai/internal/workspace"
)

// Kinds of checks. Each kind is named after the expectation that it verifies.
const (
	kindEquals      = "equals"
	kindContains    = "contains"
	kindNotContains = "not_contains"
	kindRegex       = "regex"
	kindTools       = "tools"
	kindMaxCost     = "max_cost"
	kindCheck       = "check"
	kindCriteria    = "criteria"
)

// A check needs evidence that only some output formats provide.
var (
	errNoTools = errors.New("agent did not report tool calls")
	errNoCost  = errors.New("agent did not report cost")
)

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

// Evidence is what the checks and the judge know about an attempt.
type Evidence struct {
	agent.Answer

	Input string   `json:"input"`
	Args  []string `json:"args,omitempty"`
}

// grader verifies the expectations of one attempt.
type grader struct {
	// exec runs check commands in the workspace of the attempt.
	exec      workspace.Exec
	judge     *agent.Config
	judgeExec workspace.Exec
	evidence  Evidence

	// What the judge costs this attempt. All are optional.
	judgeUsage *agent.Usage
	judgeCalls *int
	unpriced   *bool // Set when a verdict comes without a cost.
}

// score verifies every expectation that needs no judge.
func (g grader) score(ctx context.Context, e Expectations) []Check {
	response := g.evidence.Response

	var checks []Check
	if e.Equals != nil {
		equal := strings.TrimSpace(response) == strings.TrimSpace(*e.Equals)
		checks = append(checks, Check{Kind: kindEquals, Name: *e.Equals, Passed: equal})
	}

	for _, text := range e.Contains {
		checks = append(checks, Check{Kind: kindContains, Name: text, Passed: strings.Contains(response, text)})
	}

	for _, text := range e.NotContains {
		checks = append(checks, Check{Kind: kindNotContains, Name: text, Passed: !strings.Contains(response, text)})
	}

	for _, pattern := range e.Regex {
		checks = append(checks, g.regex(pattern))
	}

	if e.Tools != nil {
		checks = append(checks, g.tools(e.Tools))
	}

	if e.MaxCost != nil {
		checks = append(checks, g.maxCost(*e.MaxCost))
	}

	if len(e.Checks) > 0 {
		evidence, err := json.Marshal(g.evidence)
		input := string(evidence)

		for _, name := range slices.Sorted(maps.Keys(e.Checks)) {
			if ctx.Err() != nil {
				return checks
			}

			if err != nil {
				checks = append(checks, Check{Kind: kindCheck, Name: name, Error: err.Error()})
				continue
			}

			checks = append(checks, g.verify(ctx, name, e.Checks[name], input))
		}
	}

	return checks
}

func (g grader) regex(pattern string) Check {
	check := Check{Kind: kindRegex, Name: pattern}
	matched, err := regexp.MatchString(pattern, g.evidence.Response)
	if err != nil {
		return check.errored(err)
	}

	check.Passed = matched
	return check
}

func (g grader) tools(expected []string) Check {
	check := Check{Kind: kindTools, Name: fmt.Sprint(expected)}
	actual := g.evidence.Tools
	if actual == nil {
		return check.errored(errNoTools)
	}

	f1 := toolF1(expected, actual)
	check.F1 = &f1
	check.Passed = f1 == 1
	check.Reason = fmt.Sprintf("F1: %.3f, actual: %v", f1, actual)

	return check
}

func (g grader) maxCost(limit float64) Check {
	check := Check{Kind: kindMaxCost, Name: fmt.Sprint(limit)}
	cost := g.evidence.Cost
	if cost == nil {
		return check.errored(errNoCost)
	}

	check.Passed = *cost <= limit
	check.Reason = fmt.Sprintf("actual: %g", *cost)

	return check
}

// verify runs a check command with the evidence as its standard input.
// Exit status 1 means that the expectation failed. Any other failure means
// that the check itself could not run.
func (g grader) verify(ctx context.Context, name string, command []string, input string) Check {
	check := Check{Kind: kindCheck, Name: name}
	stdout, err := g.exec(ctx, command, input)
	check.Reason = strings.TrimSpace(stdout)

	if err == nil {
		check.Passed = true
		return check
	}

	exit, ok := errors.AsType[*exec.ExitError](err)
	if !ok || exit.ExitCode() != 1 {
		return check.errored(err)
	}

	check.Reason = cmp.Or(check.Reason, err.Error())
	return check
}

// errored marks a check that could not run.
func (c Check) errored(err error) Check {
	c.Error = err.Error()
	return c
}

// toolF1 scores the actual tool calls against the expected ones, as multisets.
// The order of the calls does not matter.
func toolF1(expected, actual []string) float64 {
	total := len(expected) + len(actual)
	if total == 0 {
		return 1
	}

	remaining := map[string]int{}

	for _, name := range expected {
		remaining[name]++
	}

	hits := 0

	for _, name := range actual {
		if remaining[name] > 0 {
			hits++
			remaining[name]--
		}
	}

	return 2 * float64(hits) / float64(total)
}
