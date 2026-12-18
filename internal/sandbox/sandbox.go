package sandbox

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

// A sandbox wraps each command in a scenario with the same execution prefix.
type Config struct {
	Create []string `yaml:"create"`
	Exec   []string `yaml:"exec"`
	Remove []string `yaml:"remove"`
}

func (c Config) Validate() error {
	if err := ValidateCommand(c.Exec); err != nil {
		return fmt.Errorf("exec: %w", err)
	}
	if (c.Create == nil) != (c.Remove == nil) {
		return errors.New("create and remove must be set together")
	}
	if c.Create != nil {
		if err := ValidateCommand(c.Create); err != nil {
			return fmt.Errorf("create: %w", err)
		}
		if err := ValidateCommand(c.Remove); err != nil {
			return fmt.Errorf("remove: %w", err)
		}
	}
	return nil
}

// Run owns the workspace and the sandbox, including cleanup after cancellation.
func (c Config) Run(ctx context.Context, fixture string, fn func(Exec) error) (err error) {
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
	host := Local(dir)
	if c.Exec == nil {
		return fn(host)
	}

	name := "essai-" + strings.ToLower(rand.Text())
	replace := strings.NewReplacer("{name}", name, "{workspace}", dir)
	expand := func(args []string) []string {
		out := slices.Clone(args)
		for i, arg := range args {
			out[i] = replace.Replace(arg)
		}
		return out
	}
	if c.Create != nil {
		_, createErr := host(ctx, expand(c.Create), "")
		// A failed create may refer to a pre-existing resource. Only clean up a unique name.
		if createErr != nil && (!usesName(c.Create) || !usesName(c.Remove)) {
			return fmt.Errorf("create %s: %w", name, createErr)
		}
		defer func() {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
			defer cancel()
			if _, e := host(cleanup, expand(c.Remove), ""); e != nil {
				err = errors.Join(err, fmt.Errorf("remove %s: %w", name, e))
			}
		}()
		if createErr != nil {
			return fmt.Errorf("create %s: %w", name, createErr)
		}
	}
	prefix := expand(c.Exec)
	return fn(func(ctx context.Context, command []string, stdin string) (string, error) {
		return host(ctx, slices.Concat(prefix, command), stdin)
	})
}

func usesName(args []string) bool {
	return slices.ContainsFunc(args, func(arg string) bool { return strings.Contains(arg, "{name}") })
}
