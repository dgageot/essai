package eval

import (
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v4"
)

// configDirPrefix marks an argument as a path relative to its YAML file.
const configDirPrefix = "{config_dir}/"

// readYAML decodes a campaign or a scenario. It rejects unknown fields,
// so that a typo is an error instead of a setting that is silently ignored.
func readYAML(path string, dest any) error {
	data, err := os.ReadFile(path) //nolint:gosec // G304: campaigns and scenarios are user-selected files.
	if err != nil {
		return err
	}
	return yaml.Load(data, dest, yaml.WithKnownFields())
}

// resolveCommand makes the marked arguments absolute, because commands run in
// a fresh workspace. It leaves other arguments alone: they can be script bodies.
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
