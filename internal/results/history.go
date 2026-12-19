package results

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"essai/internal/eval"
)

// Entry keeps history independent of the size of individual evidence logs.
type Entry struct {
	ID       string    `json:"id"`
	Started  time.Time `json:"started_at"`
	Campaign string    `json:"campaign"`
	Status   string    `json:"status"`
	Counts   *Counts   `json:"-"`
}

type Counts struct {
	Passed int `json:"passed"`
	Failed int `json:"failed"`
	Errors int `json:"errors"`
}

// History orders runs by start time, not the random suffix of their IDs.
// Reading metadata doesn't require access to the campaign or its commands.
func History(root string) ([]Entry, error) {
	runs, err := entries(root)
	if err != nil {
		return nil, err
	}

	for i, run := range runs {
		if run.Status == "running" {
			continue
		}

		var counts Counts
		if err := readJSON(filepath.Join(root, run.ID), "summary.json", &counts); err != nil {
			return nil, err
		}

		runs[i].Counts = &counts
	}

	return runs, nil
}

func entries(root string) ([]Entry, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	var runs []Entry

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		var m Entry
		if err := readJSON(filepath.Join(root, entry.Name()), "metadata.json", &m); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}

			return nil, fmt.Errorf("run %s: %w", entry.Name(), err)
		}

		if m.ID != entry.Name() {
			return nil, fmt.Errorf("unexpected run ID in %s", entry.Name())
		}

		runs = append(runs, m)
	}

	slices.SortFunc(runs, func(a, b Entry) int {
		return cmp.Or(b.Started.Compare(a.Started), cmp.Compare(b.ID, a.ID))
	})

	return runs, nil
}

// Resolve accepts a run directory, a run ID, or latest in the given history.
func Resolve(root, ref string) (string, error) {
	if ref == "latest" {
		runs, err := entries(root)
		if err != nil {
			return "", err
		}

		if len(runs) == 0 {
			return "", fmt.Errorf("no saved runs in %s", root)
		}

		return filepath.Join(root, runs[0].ID), nil
	}

	if filepath.Base(ref) == ref {
		if _, err := os.Stat(filepath.Join(root, ref)); err == nil {
			return filepath.Join(root, ref), nil
		}
	}

	return ref, nil
}

func (s *Store) Metadata() Metadata { return s.meta }

func (s *Store) Summary() (eval.Summary, error) {
	var summary eval.Summary
	err := readJSON(s.Dir, "summary.json", &summary)
	return summary, err
}
