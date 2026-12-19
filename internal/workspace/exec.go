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

const (
	// maxStdout bounds the memory that a runaway command can use.
	maxStdout = 32 << 20
	// maxStderr keeps enough diagnostics to explain a failure.
	maxStderr = 8 << 10
	// killDelay is how long a cancelled command has to release its pipes.
	killDelay = 2 * time.Second
)

// Exec runs a command with stdin as its standard input and returns its standard output.
// Optional KEY=value entries override inherited variables for this process only.
type Exec func(ctx context.Context, command []string, stdin string, env ...string) (string, error)

// ValidateCommand checks that a command names an executable and that the
// operating system can pass its arguments.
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

// Local returns an Exec that runs commands on this computer, in dir.
func Local(dir string) Exec {
	return func(ctx context.Context, command []string, stdin string, env ...string) (string, error) {
		return run(ctx, dir, command, stdin, env...)
	}
}

func run(ctx context.Context, dir string, command []string, stdin string, env ...string) (string, error) {
	stdout := limitedBuffer{limit: maxStdout}
	stderr := limitedBuffer{limit: maxStderr}

	cmd := exec.CommandContext(ctx, command[0], command[1:]...) //nolint:gosec // G204: executing commands from trusted YAML is intentional.
	cmd.Dir = dir

	if len(env) > 0 {
		// Environ includes the workspace PWD. For duplicate keys the last wins.
		cmd.Env = append(cmd.Environ(), env...)
	}

	cmd.Stdin = strings.NewReader(stdin)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = killDelay
	setProcessGroup(cmd)

	err := cmd.Run()

	// A cancelled command fails in many ways. Report the cancellation itself.
	if ctxErr := ctx.Err(); ctxErr != nil {
		return "", ctxErr
	}

	if stdout.overflow {
		return "", fmt.Errorf("%s: stdout exceeded %d bytes", command[0], maxStdout)
	}

	if err != nil {
		if diagnostics := strings.TrimSpace(stderr.String()); diagnostics != "" {
			err = fmt.Errorf("%w: %s", err, diagnostics)
		}

		return stdout.String(), fmt.Errorf("%s: %w", command[0], err)
	}

	return stdout.String(), nil
}

// limitedBuffer keeps the first limit bytes and records whether it dropped any.
// It never reports a short write, so the command keeps running.
//
// Do not embed the buffer: io.Copy would use its ReadFrom method and skip the limit.
type limitedBuffer struct {
	data     bytes.Buffer
	limit    int
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	n := min(len(p), b.limit-b.data.Len())
	b.overflow = b.overflow || n < len(p)
	b.data.Write(p[:n])

	return len(p), nil
}

func (b *limitedBuffer) String() string { return b.data.String() }
