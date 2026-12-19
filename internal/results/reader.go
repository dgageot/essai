package results

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"

	"github.com/gofrs/flock"

	"essai/internal/eval"
)

// Open refuses a live run but permits recovery after a crash releases its lock.
// No writer ever changes an existing run directory.
func Open(dir string) (*Reader, error) {
	s := &Reader{Dir: dir, fsys: os.DirFS(dir)}
	if err := s.readMetadata(); err != nil {
		return nil, fmt.Errorf("run %s: %w", dir, err)
	}

	if s.meta.Status != StatusRunning {
		return s, nil
	}

	lock := flock.New(filepath.Join(dir, ".lock"))
	ok, err := lock.TryLock()
	if err != nil {
		return nil, err
	}

	if !ok {
		return nil, errors.New("campaign is still running")
	}

	if err := lock.Close(); err != nil {
		return nil, err
	}

	// The writer may have finished between the first read and TryLock.
	if err := s.readMetadata(); err != nil {
		return nil, err
	}

	return s, nil
}

// OpenFS reads a saved run rooted at fsys. Only Open can check the host lock
// to tell a crashed writer from a live one.
func OpenFS(fsys fs.FS) (*Reader, error) {
	s := &Reader{fsys: fsys}
	if err := s.readMetadata(); err != nil {
		return nil, err
	}

	if s.meta.Status == StatusRunning {
		return nil, errors.New("campaign marked as running: open its directory to check the lock")
	}

	return s, nil
}

func readJSON(fsys fs.FS, name string, dst any) error {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return err
	}

	return json.Unmarshal(data, dst)
}

func (s *Reader) readMetadata() error {
	var m Metadata
	if err := readJSON(s.fsys, "metadata.json", &m); err != nil {
		return err
	}

	if m.Version != version {
		return fmt.Errorf("unsupported results version %d", m.Version)
	}

	n := len(m.Scenarios)
	if n == 0 || m.Repeat < 1 || m.Repeat > math.MaxInt/n || m.Planned != m.Repeat*n {
		return errors.New("invalid saved campaign plan")
	}

	s.meta = m
	return nil
}

// Disk runs retain their original directory in recovery metadata. A snapshot
// from an arbitrary filesystem only has its recorded ID.
func (s *Reader) reference() string { return cmp.Or(s.Dir, s.meta.ID) }

func (s *Reader) Metadata() Metadata { return s.meta }

// LoadCampaign reloads the original campaign with the saved CLI overrides.
// The recorder checks the inputs for changes before reusing any results.
func (s *Reader) LoadCampaign() (*eval.Campaign, error) {
	return eval.LoadWithOverrides(s.meta.Campaign, s.meta.Overrides)
}

func (s *Reader) Summary() (eval.Summary, error) {
	var summary eval.Summary
	err := readJSON(s.fsys, "summary.json", &summary)
	return summary, err
}

// Replay visits the saved attempts that a new run keeps. Resume keeps every
// finished attempt. Retry also drops the attempts that could not run, so that
// they run again. It keeps failed expectations: running those again would keep
// the better of two tries and inflate the scores.
// The caller copies the attempts into a new run; the original log stays as it is.
func (s *Reader) Replay(ctx context.Context, retry bool, visit func(eval.Result) error) error {
	return s.Visit(ctx, func(r eval.Result) error {
		if r.Interrupted || (retry && r.Status == eval.StatusError) {
			return nil
		}

		return visit(r)
	})
}

// Visit streams all saved attempts, including interrupted attempts.
func (s *Reader) Visit(ctx context.Context, visit func(eval.Result) error) error {
	f, err := s.fsys.Open("results.jsonl")
	if err != nil {
		return err
	}
	defer f.Close()

	return s.scan(ctx, f, func(r eval.Result, _ int64) error { return visit(r) })
}

// VisitOrderedJSON visits the original JSON records in scenario and attempt
// order. Only offsets are retained, even when answers are large. The log must
// support io.ReaderAt, as disk files and fstest.MapFS files do.
func (s *Run) VisitOrderedJSON(ctx context.Context, visit func(*io.SectionReader) error) error {
	f, err := s.fsys.Open("results.jsonl")
	if err != nil {
		return err
	}
	defer f.Close()

	log, ok := f.(io.ReaderAt)
	if !ok {
		return errors.New("ordered JSON requires random access to results.jsonl")
	}

	type span struct {
		attempt      int
		offset, size int64
	}
	index := make(map[string][]span)
	var offset int64

	err = s.scan(ctx, f, func(r eval.Result, size int64) error {
		// The final newline separates records and is not part of the JSON.
		index[r.Scenario] = append(index[r.Scenario], span{r.Attempt, offset, size - 1})
		offset += size
		return nil
	})
	if err != nil {
		return err
	}

	for _, scenario := range s.Summary.Scenarios {
		parts := index[scenario.Name]
		slices.SortFunc(parts, func(a, b span) int { return cmp.Compare(a.attempt, b.attempt) })

		for _, part := range parts {
			if err := ctx.Err(); err != nil {
				return err
			}

			if err := visit(io.NewSectionReader(log, part.offset, part.size)); err != nil {
				return err
			}
		}
	}

	return nil
}

// scan validates each record and reports its byte count including the newline.
func (s *Reader) scan(ctx context.Context, f io.Reader, visit func(eval.Result, int64) error) error {
	reader := bufio.NewReader(f)
	seen := make(map[eval.Key]bool)

	for n := 1; ; n++ {
		if err := ctx.Err(); err != nil {
			return err
		}

		line, err := reader.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			// A hard crash may leave a partial final write, never an interior one.
			if len(line) > 0 && s.meta.Status != StatusRunning {
				return fmt.Errorf("truncated result at line %d", n)
			}

			if s.meta.Status == StatusCompleted && len(seen) != s.meta.Planned {
				return errors.New("incomplete results log")
			}

			return nil
		}

		if err != nil {
			return err
		}

		var r eval.Result
		if err := json.Unmarshal(line, &r); err != nil {
			return fmt.Errorf("result line %d: %w", n, err)
		}

		if s.meta.Scenarios[r.Scenario] == "" || r.Attempt < 1 || r.Attempt > s.meta.Repeat || (r.Status != eval.StatusPass && r.Status != eval.StatusFail && r.Status != eval.StatusError) {
			return fmt.Errorf("invalid attempt at line %d", n)
		}

		if seen[r.Key()] {
			return fmt.Errorf("duplicate attempt at line %d", n)
		}

		seen[r.Key()] = true

		if err := visit(r, int64(len(line))); err != nil {
			return err
		}
	}
}
