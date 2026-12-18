package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

type Exec func(ctx context.Context, command []string, stdin string) (string, error)

func ValidateCommand(command []string) error {
	if len(command) == 0 || strings.TrimSpace(command[0]) == "" {
		return errors.New("expected a non-empty command")
	}
	for _, arg := range command {
		if strings.ContainsRune(arg, 0) {
			return errors.New("command contains a null byte")
		}
	}
	return nil
}

func Local(dir string) Exec {
	return func(ctx context.Context, command []string, stdin string) (string, error) {
		cmd := exec.CommandContext(ctx, command[0], command[1:]...) //nolint:gosec // G204: executing commands from trusted YAML is intentional.
		cmd.Dir = dir
		cmd.Stdin = strings.NewReader(stdin)
		cmd.WaitDelay = 2 * time.Second
		setProcessGroup(cmd)
		out := buffer{limit: 32 << 20}
		diagnostics := buffer{limit: 8 << 10}
		cmd.Stdout, cmd.Stderr = &out, &diagnostics
		err := cmd.Run()
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if out.overflow {
			return "", fmt.Errorf("%s: stdout exceeded %d bytes", command[0], out.limit)
		}
		if err != nil {
			if msg := strings.TrimSpace(diagnostics.String()); msg != "" {
				err = fmt.Errorf("%w: %s", err, msg)
			}
			return out.String(), fmt.Errorf("%s: %w", command[0], err)
		}
		return out.String(), nil
	}
}

type buffer struct {
	data     bytes.Buffer
	limit    int
	overflow bool
}

func (b *buffer) Write(p []byte) (int, error) {
	n := min(len(p), b.limit-b.data.Len())
	b.overflow = b.overflow || n < len(p)
	b.data.Write(p[:n])
	return len(p), nil
}

func (b *buffer) String() string { return b.data.String() }
