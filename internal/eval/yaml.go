package eval

import (
	"io/fs"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v4"
)

// configDirPrefix marks an argument as a path relative to its YAML file.
const configDirPrefix = "{config_dir}/"

// YAMLError keeps the exact input that failed, including for in-memory files.
// Error deliberately omits the source: only the CLI decides when to show it.
type YAMLError struct {
	Path   string
	Source []byte
	Err    error
}

func (e *YAMLError) Error() string { return e.Err.Error() }
func (e *YAMLError) Unwrap() error { return e.Err }

// readYAML decodes a campaign or a scenario. It rejects unknown fields,
// so that a typo is an error instead of a setting that is silently ignored.
func (open openDir) readYAML(path string, dest any) ([]byte, error) {
	fsys, err := open(filepath.Dir(path))
	if err != nil {
		return nil, err
	}

	data, err := fs.ReadFile(fsys, filepath.Base(path))
	if err != nil {
		return nil, err
	}

	if err := yaml.Load(data, dest, yaml.WithKnownFields()); err != nil {
		return nil, &YAMLError{Path: path, Source: data, Err: err}
	}

	return data, nil
}

// resolveCommand resolves marked arguments relative to the declaring YAML.
// It leaves other arguments alone: they can be script bodies.
func resolveCommand(dir string, command []string) {
	for i, arg := range command {
		if path, ok := strings.CutPrefix(arg, configDirPrefix); ok {
			command[i] = filepath.Join(dir, path)
		}
	}
}

// resolvePath returns path relative to dir, unless it is absolute.
func resolvePath(dir, path string) string {
	if filepath.IsAbs(path) {
		return path
	}

	return filepath.Join(dir, path)
}
