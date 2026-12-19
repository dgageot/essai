package eval

import (
	"fmt"
	"io/fs"
	"os"
)

// Fixture is the directory of initial files of a scenario. It is empty when
// the scenario starts in an empty workspace.
//
// A scenario names its fixture relative to its own file. Each attempt works on
// its own copy, so that an agent can change the files freely.
type Fixture string

// resolve interprets a relative fixture path from the scenario directory.
func (f Fixture) resolve(dir string) Fixture {
	if f == "" {
		return ""
	}

	return Fixture(resolvePath(dir, string(f)))
}

// fixture checks the directory now, but reads its files on each attempt.
func (open openDir) fixture(f Fixture) (fs.FS, error) {
	files, err := open(string(f))
	if err != nil {
		return nil, fmt.Errorf("fixture %s: %w", f, err)
	}

	info, err := fs.Stat(files, ".")
	if err != nil {
		return nil, fmt.Errorf("fixture %s: %w", f, err)
	}

	if !info.IsDir() {
		return nil, fmt.Errorf("%s: fixture must be a directory", f)
	}

	return files, nil
}

func (s Scenario) copyFixture(dir string) error {
	if s.fixtureFS == nil {
		return nil
	}

	if err := os.CopyFS(dir, s.fixtureFS); err != nil {
		return fmt.Errorf("copy fixture: %w", err)
	}

	return nil
}
