// Package results persists completed attempts independently of terminal output.
package results

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/gofrs/flock"

	"essai/internal/eval"
)

const version = 1

type Metadata struct {
	Version      int               `json:"version"`
	Overrides    eval.Overrides    `json:"overrides,omitzero"`
	ID           string            `json:"id"`
	Parent       string            `json:"parent,omitempty"`
	Campaign     string            `json:"campaign"`
	Fingerprint  string            `json:"fingerprint"`
	Scenarios    map[string]string `json:"scenarios"`
	Started      time.Time         `json:"started_at"`
	Finished     *time.Time        `json:"finished_at,omitempty"`
	Planned      int               `json:"planned_attempts"`
	Repeat       int               `json:"repeat"`
	Concurrency  int               `json:"concurrency"`
	Status       string            `json:"status"`
	EssaiVersion string            `json:"essai_version,omitempty"`
	Revision     string            `json:"revision,omitempty"`
}

type Store struct {
	Dir  string
	meta Metadata
	log  *os.File
	lock *flock.Flock
}

func Create(ctx context.Context, c *eval.Campaign, parent string) (*Store, error) {
	fingerprint, scenarios, err := fingerprints(ctx, c)
	if err != nil {
		return nil, err
	}

	if err := os.MkdirAll(c.Results, 0o700); err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	name := strings.TrimSuffix(filepath.Base(c.Path), filepath.Ext(c.Path))
	dir, err := os.MkdirTemp(c.Results, now.Format("20060102T150405Z-")+name+"-")
	if err != nil {
		return nil, err
	}

	meta := Metadata{
		Version: version, Overrides: c.Overrides, ID: filepath.Base(dir), Parent: parent, Campaign: c.Path,
		Fingerprint: fingerprint, Scenarios: scenarios, Started: now, Status: "running",
		Planned: len(c.Scenarios) * c.Repeat, Repeat: c.Repeat, Concurrency: c.Concurrency,
	}

	if info, ok := debug.ReadBuildInfo(); ok {
		meta.EssaiVersion = info.Main.Version

		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" {
				meta.Revision = setting.Value
			}
		}
	}

	s := &Store{Dir: dir, meta: meta, lock: flock.New(filepath.Join(dir, ".lock"))}
	if err := s.init(); err != nil {
		return nil, errors.Join(err, s.close(), os.RemoveAll(dir))
	}

	return s, nil
}

func (s *Store) init() error {
	if err := s.lock.Lock(); err != nil {
		return err
	}

	data, err := os.ReadFile(s.meta.Campaign)
	if err != nil {
		return err
	}

	if err := os.WriteFile(filepath.Join(s.Dir, "campaign.yaml"), data, 0o600); err != nil { //nolint:gosec // G703: new private run directory and a fixed filename.
		return err
	}

	s.log, err = os.OpenFile(filepath.Join(s.Dir, "results.jsonl"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}

	return writeJSON(s.Dir, "metadata.json", s.meta)
}

func (s *Store) close() error {
	var err error
	if s.log != nil {
		err = s.log.Close()
	}

	return errors.Join(err, s.lock.Close())
}

// Append writes a single recoverable record. Only the coordinator calls it.
func (s *Store) Append(r eval.Result) error {
	if err := json.NewEncoder(s.log).Encode(r); err != nil {
		return err
	}

	return s.log.Sync()
}

func (s *Store) Finish(summary eval.Summary) error {
	finished := time.Now().UTC()
	s.meta.Finished = &finished
	s.meta.Status = "interrupted"

	if summary.Complete {
		s.meta.Status = "completed"
	}

	return errors.Join(writeJSON(s.Dir, "summary.json", summary), writeJSON(s.Dir, "metadata.json", s.meta), s.close())
}

func writeJSON(dir, name string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path+".tmp", append(data, '\n'), 0o600); err != nil {
		return err
	}

	return os.Rename(path+".tmp", path)
}

func readJSON(dir, name string, dst any) error {
	data, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // G304: user-selected results.
	if err != nil {
		return err
	}

	return json.Unmarshal(data, dst)
}

// Open refuses a live run but permits recovery after a crash releases its lock.
// No writer ever changes an existing run directory.
func Open(dir string) (*Store, error) {
	s := &Store{Dir: dir}
	if err := readJSON(dir, "metadata.json", &s.meta); err != nil {
		return nil, err
	}

	if s.meta.Version != version {
		return nil, fmt.Errorf("unsupported results version %d", s.meta.Version)
	}

	if len(s.meta.Scenarios) == 0 || s.meta.Repeat < 1 || s.meta.Planned != s.meta.Repeat*len(s.meta.Scenarios) {
		return nil, errors.New("invalid saved campaign plan")
	}

	if s.meta.Status == "running" {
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

		if err := readJSON(dir, "metadata.json", &s.meta); err != nil {
			return nil, err
		}
	}

	return s, nil
}

func (s *Store) Campaign(ctx context.Context) (*eval.Campaign, error) {
	c, err := eval.LoadWithOverrides(s.meta.Campaign, s.meta.Overrides)
	if err != nil {
		return nil, err
	}

	fingerprint, _, err := fingerprints(ctx, c)
	if err != nil {
		return nil, err
	}

	if fingerprint != s.meta.Fingerprint || c.Repeat != s.meta.Repeat || c.Concurrency != s.meta.Concurrency {
		return nil, errors.New("campaign, scenarios or fixtures changed since the original run")
	}

	return c, nil
}

// Replay visits the saved attempts that a new run keeps. Resume keeps every
// finished attempt. Retry also drops the attempts that could not run, so that
// they run again. It keeps failed expectations: running those again would keep
// the better of two tries and inflate the scores.
// The caller copies the attempts into a new run; the original log stays as it is.
func (s *Store) Replay(ctx context.Context, retry bool, visit func(eval.Result) error) error {
	return s.Visit(ctx, func(r eval.Result) error {
		if r.Interrupted || (retry && r.Status == eval.StatusError) {
			return nil
		}

		return visit(r)
	})
}

// Visit streams all saved attempts, including interrupted attempts.
func (s *Store) Visit(ctx context.Context, visit func(eval.Result) error) error {
	f, err := os.Open(filepath.Join(s.Dir, "results.jsonl"))
	if err != nil {
		return err
	}
	defer f.Close()

	reader := bufio.NewReader(f)
	seen := make(map[eval.Key]bool)

	for n := 1; ; n++ {
		if err := ctx.Err(); err != nil {
			return err
		}

		line, err := reader.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			// A hard crash may leave a partial final write, never an interior one.
			if len(line) > 0 && s.meta.Status != "running" {
				return fmt.Errorf("truncated result at line %d", n)
			}

			if s.meta.Status == "completed" && len(seen) != s.meta.Planned {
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

		if err := visit(r); err != nil {
			return err
		}
	}
}
