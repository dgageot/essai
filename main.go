// Command essai evaluates AI agents against reusable scenarios.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"essai/internal/cli"
)

// Exit codes. Keep them in sync with the command overview in internal/cli.
const (
	exitChecksFailed = 1
	exitError        = 2
)

func main() {
	// A reader that closes the report early must not kill the process: the
	// write fails instead, and the campaign stops and tears down as usual.
	signal.Ignore(syscall.SIGPIPE)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := exitCode(cli.RunWithProgress(ctx, os.Args[1:], os.Stdout, os.Stderr))
	stop()

	os.Exit(code)
}

// exitCode maps an error to an exit code. It prints the error, unless the
// report or the help already describes it.
func exitCode(err error) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, cli.ErrChecksFailed):
		return exitChecksFailed
	case errors.Is(err, cli.ErrExecution), errors.Is(err, cli.ErrUsage):
		return exitError
	default:
		fmt.Fprintln(os.Stderr, cli.FormatError(os.Stderr, err))
		return exitError
	}
}
