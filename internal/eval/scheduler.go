package eval

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"essai/internal/workspace"
)

// Event describes a phase transition, completion or refresh. Events are delivered serially. Only a done event carries a result.
type Event struct {
	Key

	Phase  Phase
	Time   time.Time
	Result *Result
}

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

// Run collects a report in scenario order; notifications arrive in completion order.
func (c *Campaign) Run(ctx context.Context, onResult func(Result)) Report {
	report, _ := c.Execute(ctx, Options{Collect: true, OnEvent: func(e Event) error {
		if e.Result != nil && onResult != nil {
			onResult(*e.Result)
		}

		return nil
	}})

	return report
}

// Execute runs a campaign. Only the coordinator updates results and calls observers.
func (c *Campaign) Execute(ctx context.Context, opts Options) (Report, error) {
	start := time.Now()

	if c.Limits.Duration > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Limits.Duration)
		defer cancel()
	}

	a := newAccumulator(c.Repeat, c.Scenarios)
	var report Report

	add := func(r Result) {
		a.add(r)

		if opts.Collect {
			report.Results = append(report.Results, r)
		}
	}

	var previous map[Key]bool
	if opts.Replay != nil {
		previous = make(map[Key]bool)
		err := opts.Replay(func(r Result) error {
			if _, ok := a.index[r.Scenario]; !ok || r.Attempt < 1 || r.Attempt > c.Repeat || previous[r.Key()] {
				return fmt.Errorf("invalid saved attempt %q #%d", r.Scenario, r.Attempt)
			}

			previous[r.Key()] = true
			add(r)
			return nil
		})
		if err != nil {
			report.Summary = a.finish(time.Since(start), err.Error())
			return report, err
		}

		a.s.Reused = a.s.Runs
	}

	var err error
	if a.s.Runs < a.s.Planned {
		err = workspace.With(ctx, opts.Exec, func(w workspace.Workspace) (err error) {
			defer func() { err = errors.Join(err, cleanup(ctx, w, "after", c.After)) }()

			if err := prepare(ctx, w, "before", c.Before); err != nil {
				return err
			}

			// Limits apply to new work, not evidence replayed from a prior run.
			return c.schedule(ctx, previous, a.s.Planned, opts, func(e Event) error {
				if e.Result != nil {
					add(*e.Result)
				}

				if opts.OnEvent != nil {
					return opts.OnEvent(e)
				}

				return nil
			})
		})
	}

	if ctx.Err() != nil && !errors.Is(err, ctx.Err()) {
		err = errors.Join(err, ctx.Err())
	}

	var reason string
	if err != nil {
		reason = err.Error()
	}

	report.Summary = a.finish(time.Since(start), reason)
	slices.SortFunc(report.Results, func(x, y Result) int {
		return cmp.Or(cmp.Compare(a.index[x.Scenario], a.index[y.Scenario]), cmp.Compare(x.Attempt, y.Attempt))
	})

	return report, err
}

// spending is what the limits know about the attempts of this invocation.
type spending struct {
	errors   int
	cost     float64
	unpriced string // The first attempt that answered without a cost.
}

func (s *spending) add(r *Result) {
	if r.Status == StatusError {
		s.errors++
	}

	for _, cost := range []*float64{r.Cost, r.JudgeUsage.Cost} {
		if cost != nil {
			s.cost += *cost
		}
	}

	if r.unpriced && s.unpriced == "" {
		s.unpriced = fmt.Sprintf("%s #%d", r.Scenario, r.Attempt)
	}
}

// exceeded names the limit that stops new attempts, if any.
func (l Limits) exceeded(s spending) error {
	switch {
	case l.Errors > 0 && s.errors >= l.Errors:
		return errors.New("campaign error limit reached")
	case l.Cost > 0 && s.cost >= l.Cost:
		return errors.New("campaign cost limit reached")
	case l.Cost > 0 && s.unpriced != "":
		// The limit only sees reported costs. It must not look satisfied
		// while the campaign spends money that it cannot count.
		return fmt.Errorf("campaign cost limit cannot be enforced: %s reported no cost", s.unpriced)
	}

	return nil
}

// schedule launches at most concurrency attempts, in rounds. The coordinator
// drains every started attempt even when the parent or the report writer fails.
func (c *Campaign) schedule(ctx context.Context, previous map[Key]bool, planned int, opts Options, observe func(Event) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	limit := min(c.Concurrency, planned-len(previous))
	var slots chan struct{}
	if c.Judge != nil && c.Judge.Concurrency > 0 && c.Judge.Concurrency < limit {
		slots = make(chan struct{}, c.Judge.Concurrency)
	}

	events := make(chan Event, limit)
	emit := func(e Event) { events <- e }

	var tick <-chan time.Time
	if opts.Live {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		tick = ticker.C
	}

	var active, next, finished int
	var spent spending
	var stopped, writeErr error

	var delay <-chan time.Time
	var interval time.Duration
	if rate := c.Limits.Rate; rate > 0 {
		interval = time.Duration(min(float64(time.Second)/rate, 9e18))
	}

	for {
		if ctx.Err() != nil {
			stopped = ctx.Err()
		}

		if stopped == nil && next < planned {
			stopped = c.Limits.exceeded(spent)
		}

		if stopped == nil && next < planned && active < limit && delay == nil {
			scenario := c.Scenarios[next%len(c.Scenarios)]
			n := next/len(c.Scenarios) + 1
			next++

			if previous[Key{scenario.Name, n}] {
				continue
			}

			active++
			go func() {
				worker := attempt{campaign: c, exec: opts.Exec, slots: slots, emit: emit}
				r := worker.run(ctx, scenario, n)
				emit(Event{Key: r.Key(), Phase: PhaseDone, Time: time.Now(), Result: &r})
			}()

			if interval > 0 {
				delay = time.After(interval)
			}

			continue
		}

		if active == 0 && (stopped != nil || finished+len(previous) == planned) {
			break
		}

		var done <-chan struct{}
		if stopped == nil {
			done = ctx.Done()
		}

		select {
		case <-done:
			stopped = ctx.Err()

		case now := <-tick:
			if err := observe(Event{Time: now}); err != nil && writeErr == nil {
				writeErr = err
				cancel()
			}

		case <-delay:
			delay = nil

		case e := <-events:
			if r := e.Result; r != nil {
				active--
				finished++
				spent.add(r)
			}

			if err := observe(e); err != nil && writeErr == nil {
				writeErr = err
				cancel()
			}
		}
	}

	if writeErr != nil {
		return writeErr
	}

	if finished+len(previous) == planned && ctx.Err() == nil {
		return nil
	}

	return stopped
}
