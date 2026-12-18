package workspace

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

type Workspace struct {
	Exec Exec
	vars *strings.Replacer
}

func With(ctx context.Context, fixture string, fn func(Workspace) error) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "essai-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	if fixture != "" {
		if err := os.CopyFS(dir, os.DirFS(fixture)); err != nil {
			return fmt.Errorf("copy fixture: %w", err)
		}
	}
	name := "essai-" + strings.ToLower(rand.Text())
	return fn(Workspace{
		Exec: Local(dir),
		vars: strings.NewReplacer("{name}", name, "{workspace}", dir),
	})
}

// Expand campaign arguments before inserting scenario input or arguments.
func (w Workspace) Expand(command []string) []string {
	args := slices.Clone(command)
	for i, arg := range command {
		args[i] = w.vars.Replace(arg)
	}
	return args
}

func (w Workspace) WithPrefix(prefix []string) Exec {
	if len(prefix) == 0 {
		return w.Exec
	}
	prefix = w.Expand(prefix)
	return func(ctx context.Context, command []string, stdin string) (string, error) {
		return w.Exec(ctx, slices.Concat(prefix, command), stdin)
	}
}
