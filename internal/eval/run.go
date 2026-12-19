package eval

import (
	"context"
	"errors"
	"fmt"
	"time"

	"essai/internal/agent"
	"essai/internal/workspace"
)

const teardownTimeout = time.Minute

type Status string

const (
	StatusPass  Status = "pass"
	StatusFail  Status = "fail"
	StatusError Status = "error"
)

// Key identifies one logical attempt, including across retries.
type Key struct {
	Scenario string `json:"scenario"`
	Attempt  int    `json:"attempt"`
}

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

type Problem struct {
	Phase   Phase  `json:"phase"`
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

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

func (r *Result) Key() Key { return Key{r.Scenario, r.Attempt} }

func (r *Result) problem(phase Phase, err error) {
	kind := "execution"

	switch {
	case errors.Is(err, context.DeadlineExceeded):
		kind = "timeout"
	case errors.Is(err, context.Canceled):
		kind = "canceled"
	case phase == PhaseJudge:
		kind = "judge"
	case phase == PhaseChecks:
		kind = "verification"
	}

	r.Problems = append(r.Problems, Problem{phase, kind, err.Error()})
}

type Report struct {
	Results []Result `json:"results"`
	Summary Summary  `json:"summary"`
}

type attempt struct {
	campaign *Campaign
	exec     workspace.Exec
	slots    chan struct{}
	emit     func(Event)
	result   Result
	phase    Phase
	since    time.Time
}

func (a *attempt) enter(phase Phase) {
	now := time.Now()

	if a.phase != "" {
		a.result.Timings[a.phase] = now.Sub(a.since).Milliseconds()
	}

	a.phase, a.since = phase, now

	if phase != PhaseDone {
		a.emit(Event{Key: a.result.Key(), Phase: phase, Time: now})
	}
}

func (a *attempt) run(parent context.Context, s Scenario, n int) Result {
	start := time.Now()
	ctx, cancel := context.WithTimeout(parent, a.campaign.Timeout)
	defer cancel()

	r := &a.result
	*r = Result{
		Scenario: s.Name, Attempt: n, Started: start.UTC(),
		Timings: make(map[Phase]int64), Evidence: Evidence{Input: s.Input, Args: s.Args},
	}

	a.enter(PhaseFixture)
	err := workspace.With(ctx, a.exec, func(w workspace.Workspace) error {
		if err := s.copyFixture(w.Dir); err != nil {
			return err
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		return a.evaluate(parent, ctx, w, s.Expect)
	})
	if err != nil {
		r.Error = err.Error()

		if len(r.Problems) == 0 {
			r.problem(a.phase, err)
		}

		r.Interrupted = parent.Err() != nil && errors.Is(err, parent.Err())
	}

	a.enter(PhaseDone)
	r.DurationMS = time.Since(start).Milliseconds()
	r.Status = status(r.Checks, err)

	return *r
}

// evaluate runs setup, the agent, the checks and the judge, then teardown.
// ctx ends with the timeout of the attempt. parent only ends with the campaign.
func (a *attempt) evaluate(parent, ctx context.Context, w workspace.Workspace, expect Expectations) (err error) {
	c, r := a.campaign, &a.result

	defer func() {
		if err != nil {
			r.problem(a.phase, err)
		}

		a.enter(PhaseTeardown)
		if cleanupErr := cleanup(ctx, w, "teardown", c.Teardown); cleanupErr != nil {
			r.problem(PhaseTeardown, cleanupErr)
			err = errors.Join(err, cleanupErr)
		}
	}()

	a.enter(PhaseSetup)
	if err := prepare(ctx, w, "setup", c.Setup); err != nil {
		return err
	}

	a.enter(PhaseRun)
	r.Answer, err = runAgent(ctx, w, c.Runner, r.Input, r.Args...)
	if err != nil {
		return fmt.Errorf("run: %w", err)
	}

	r.unpriced = r.Cost == nil

	a.enter(PhaseChecks)
	g := grader{
		exec: w.WithPrefix(c.CheckPrefix), judge: c.Judge, judgeExec: a.exec, evidence: r.Evidence,
		judgeUsage: &r.JudgeUsage, judgeCalls: &r.JudgeCalls, unpriced: &r.unpriced,
	}
	r.Checks = g.score(ctx, expect)
	if err := ctx.Err(); err != nil {
		return err
	}

	if len(expect.Criteria) > 0 {
		if err := a.judge(parent, ctx, g, expect.Criteria); err != nil {
			return err
		}
	}

	for _, check := range r.Checks {
		if check.Error == "" {
			continue
		}

		phase := PhaseChecks
		if check.Kind == kindCriteria {
			phase = PhaseJudge
		}

		r.problem(phase, errors.New(check.Error))
	}

	return nil
}

// judge adds the verdicts on the criteria to the result. When the campaign
// limits the judge, the attempt first waits for its turn.
func (a *attempt) judge(parent, ctx context.Context, g grader, criteria []string) error {
	if a.slots != nil {
		// Other attempts hold the judge. The wait is not the fault of this
		// attempt, so it does not consume its timeout: the judge gets the
		// time that was left when the wait began.
		deadline, _ := ctx.Deadline()
		left := time.Until(deadline)

		a.enter(PhaseJudgeWait)
		select {
		case a.slots <- struct{}{}:
			defer func() { <-a.slots }()
		case <-parent.Done():
			return parent.Err()
		}

		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(parent, left)
		defer cancel()
	}

	a.enter(PhaseJudge)
	a.result.Checks = append(a.result.Checks, g.criteria(ctx, criteria)...)

	return ctx.Err()
}

func prepare(ctx context.Context, w workspace.Workspace, phase string, steps [][]string) error {
	for i, command := range steps {
		if _, err := w.Exec(ctx, w.Expand(command), ""); err != nil {
			return fmt.Errorf("%s step %d: %w", phase, i+1, err)
		}
	}

	return nil
}

// Cleanup is bounded but independent of the attempt or campaign deadline.
func cleanup(ctx context.Context, w workspace.Workspace, phase string, steps [][]string) error {
	if len(steps) == 0 {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), teardownTimeout)
	defer cancel()

	var failures error

	for i, command := range steps {
		if _, err := w.Exec(ctx, w.Expand(command), ""); err != nil {
			failures = errors.Join(failures, fmt.Errorf("%s step %d: %w", phase, i+1, err))
		}
	}

	return failures
}

// runAgent runs an agent command in a workspace.
func runAgent(ctx context.Context, w workspace.Workspace, a agent.Config, input string, args ...string) (agent.Answer, error) {
	a.Command = w.Expand(a.Command)
	return a.Run(ctx, w.Exec, input, args...)
}

func status(checks []Check, err error) Status {
	if err != nil {
		return StatusError
	}

	result := StatusPass

	for _, check := range checks {
		if check.Error != "" {
			return StatusError
		}

		if !check.Passed {
			result = StatusFail
		}
	}

	return result
}
