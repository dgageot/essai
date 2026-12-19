package agent

import (
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
)

// environment holds the original YAML values, never the resolved credentials.
type environment map[string]string

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (e environment) validate() error {
	for _, name := range slices.Sorted(maps.Keys(e)) {
		value := e[name]

		if !envName.MatchString(name) {
			return fmt.Errorf("env: invalid variable name %q", name)
		}

		if strings.ContainsRune(value, 0) {
			return fmt.Errorf("env.%s: value contains a null byte", name)
		}

		if source, ok := strings.CutPrefix(value, "env://"); ok && !envName.MatchString(source) {
			return fmt.Errorf("env.%s: expected env://VARIABLE", name)
		}

		if ref, ok := strings.CutPrefix(value, "op://"); ok {
			parts := strings.Split(ref, "/")
			if len(parts) < 3 || slices.ContainsFunc(parts, func(s string) bool { return strings.TrimSpace(s) == "" }) {
				return fmt.Errorf("env.%s: expected op://vault/item/field", name)
			}
		}
	}

	return nil
}

// prepare resolves environment aliases per invocation. Give 1Password only
// references via the child environment; op run handles resolution and masking.
func (e environment) prepare(command []string) ([]string, []string, error) {
	if len(e) == 0 {
		return command, nil, nil
	}

	env := make([]string, 0, len(e))
	var useOP bool

	for _, name := range slices.Sorted(maps.Keys(e)) {
		value := e[name]

		if source, ok := strings.CutPrefix(value, "env://"); ok {
			value, ok = os.LookupEnv(source)
			if !ok {
				return nil, nil, fmt.Errorf("env.%s: environment variable %s is not set", name, source)
			}
		}

		useOP = useOP || strings.HasPrefix(value, "op://")
		env = append(env, name+"="+value)
	}

	if useOP {
		command = slices.Concat([]string{"op", "run", "--"}, command)
	}

	return command, env, nil
}
