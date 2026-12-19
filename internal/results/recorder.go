package results

import (
	"context"
	"errors"
	"fmt"

	"essai/internal/eval"
)

// New describes a recording. Only Run reads inputs or creates files.
func New(c *eval.Campaign, previous *Reader) *Recorder {
	return &Recorder{campaign: c, previous: previous}
}

// Run returns nil only if the recording cannot be created. Otherwise callers
// can report on the run even if execution, replay or finalization fails.
func (r *Recorder) Run(ctx context.Context, opts Options) (run *Run, err error) {
	s, err := createStore(ctx, r.campaign, r.previous)
	if err != nil {
		return nil, fmt.Errorf("create results: %w", err)
	}
	defer func() { err = errors.Join(err, s.close()) }()

	if opts.OnDir != nil {
		opts.OnDir(s.Dir)
	}

	execution := eval.Options{Exec: opts.Exec, Live: opts.Live}
	if r.previous != nil {
		execution.Replay = func(add func(eval.Result) error) error {
			return r.previous.Replay(ctx, opts.Retry, add)
		}
	}

	execution.OnEvent = func(e eval.Event) error {
		if e.Result != nil {
			if err := s.append(*e.Result); err != nil {
				return fmt.Errorf("save attempt: %w", err)
			}
		}

		if opts.OnEvent != nil {
			return opts.OnEvent(e)
		}

		return nil
	}

	report, err := r.campaign.Execute(ctx, execution)
	run = &Run{Reader: &s.Reader, Summary: report.Summary}

	return run, errors.Join(err, s.finish(run.Summary))
}
