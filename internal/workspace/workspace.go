// Package workspace runs commands in temporary directories.
package workspace

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"slices"
	"strings"
)

// Workspace is a temporary directory with a unique name.
type Workspace struct {
	// Dir is the path of the directory.
	Dir string
	// Exec runs commands in the directory.
	Exec Exec

	// vars replaces the {name} and {workspace} placeholders.
	vars *strings.Replacer
}

// With calls fn with a fresh, empty directory.
// A nil exec runs commands locally. The directory is removed when fn returns.
func With(ctx context.Context, exec Exec, fn func(Workspace) error) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}

	dir, err := os.MkdirTemp("", "essai-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()

	if exec == nil {
		exec = Local(dir)
	}

	name := "essai-" + strings.ToLower(rand.Text())
	return fn(Workspace{
		Dir:  dir,
		Exec: exec,
		vars: strings.NewReplacer("{name}", name, "{workspace}", dir),
	})
}

// Expand returns a copy of command with the workspace placeholders replaced.
// Call it before adding scenario data, which must stay unchanged.
func (w Workspace) Expand(command []string) []string {
	expanded := slices.Clone(command)

	for i, arg := range expanded {
		expanded[i] = w.vars.Replace(arg)
	}

	return expanded
}

// WithPrefix returns an Exec that runs each command behind prefix,
// for example to reach a container. An empty prefix runs commands directly.
func (w Workspace) WithPrefix(prefix []string) Exec {
	if len(prefix) == 0 {
		return w.Exec
	}

	prefix = w.Expand(prefix)
	return func(ctx context.Context, command []string, stdin string, env ...string) (string, error) {
		return w.Exec(ctx, slices.Concat(prefix, command), stdin, env...)
	}
}
