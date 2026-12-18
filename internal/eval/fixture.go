package eval

import (
	"fmt"
	"os"
)

// Fixture is the directory of initial files of a scenario. It is empty when
// the scenario starts in an empty workspace.
//
// A scenario names its fixture relative to its own file. Each attempt works on
// its own copy, so that an agent can change the files freely.
type Fixture string

// resolve makes a relative fixture absolute. Relative paths start in dir,
// the directory of the scenario file.
func (f Fixture) resolve(dir string) Fixture {
	if f == "" {
		return ""
	}
	return Fixture(resolvePath(dir, string(f)))
}

// validate checks that the fixture exists and is a directory.
func (f Fixture) validate() error {
	if f == "" {
		return nil
	}
	info, err := os.Stat(string(f))
	if err != nil {
		return fmt.Errorf("fixture: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s: fixture must be a directory", f)
	}
	return nil
}

// copyTo copies the files of the fixture into dir.
func (f Fixture) copyTo(dir string) error {
	if f == "" {
		return nil
	}
	if err := os.CopyFS(dir, os.DirFS(string(f))); err != nil {
		return fmt.Errorf("copy fixture: %w", err)
	}
	return nil
}
