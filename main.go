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

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)

	err := cli.Run(ctx, os.Args[1:], os.Stdout)
	stop()

	if err == nil {
		return
	}
	if errors.Is(err, cli.ErrChecksFailed) {
		os.Exit(1)
	}
	if !errors.Is(err, cli.ErrExecution) {
		fmt.Fprintln(os.Stderr, err)
	}
	os.Exit(2)
}
