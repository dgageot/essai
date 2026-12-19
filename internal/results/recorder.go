package results

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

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
	run = &Run{Reader: &s.Reader, Summary: report.Summary, records: s.records}

	return run, errors.Join(err, s.finish(run.Summary))
}

// VisitOrderedJSON visits the JSON that this run saved for each attempt, in
// scenario and attempt order. It reads each record at the position noted when
// saving it, without parsing the log again: only positions stay in memory, and
// a partial final write does not hide the attempts saved before it. The log
// must support io.ReaderAt, as disk files and fstest.MapFS files do.
func (r *Run) VisitOrderedJSON(ctx context.Context, visit func(*io.SectionReader) error) error {
	f, err := r.fsys.Open("results.jsonl")
	if err != nil {
		return err
	}
	defer f.Close()

	log, ok := f.(io.ReaderAt)
	if !ok {
		return errors.New("ordered JSON requires random access to results.jsonl")
	}

	saved := make(map[string][]record)
	for _, attempt := range r.records {
		saved[attempt.Scenario] = append(saved[attempt.Scenario], attempt)
	}

	for _, scenario := range r.Summary.Scenarios {
		attempts := saved[scenario.Name]
		slices.SortFunc(attempts, func(a, b record) int { return cmp.Compare(a.Attempt, b.Attempt) })

		for _, attempt := range attempts {
			if err := ctx.Err(); err != nil {
				return err
			}

			if err := visit(io.NewSectionReader(log, attempt.offset, attempt.size)); err != nil {
				return err
			}
		}
	}

	return nil
}
