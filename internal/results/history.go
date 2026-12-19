package results

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
)

// History orders runs by start time, not the random suffix of their IDs.
// Reading metadata doesn't require access to the campaign or its commands.
func History(root string) ([]Entry, error) {
	return HistoryFS(os.DirFS(root))
}

// HistoryFS lists runs in the immediate subdirectories of fsys.
func HistoryFS(fsys fs.FS) ([]Entry, error) {
	runs, err := entries(fsys)
	if err != nil {
		return nil, err
	}

	for i, run := range runs {
		if run.Status == StatusRunning {
			continue
		}

		var counts Counts
		if err := readJSON(fsys, path.Join(run.ID, "summary.json"), &counts); err != nil {
			return nil, err
		}

		runs[i].Counts = &counts
	}

	return runs, nil
}

func entries(fsys fs.FS) ([]Entry, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if errors.Is(err, fs.ErrNotExist) {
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
		if err := readJSON(fsys, path.Join(entry.Name(), "metadata.json"), &m); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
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

// OpenRef opens a run by directory, ID or the latest entry in the given history.
func OpenRef(root, ref string) (*Reader, error) {
	fsys := os.DirFS(root)

	if ref == "latest" {
		runs, err := entries(fsys)
		if err != nil {
			return nil, err
		}

		if len(runs) == 0 {
			return nil, fmt.Errorf("no saved runs in %s", root)
		}

		return Open(filepath.Join(root, runs[0].ID))
	}

	if filepath.Base(ref) == ref {
		if _, err := fs.Stat(fsys, ref); err == nil {
			return Open(filepath.Join(root, ref))
		}
	}

	return Open(ref)
}
