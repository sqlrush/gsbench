package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/sqlrush/gsbench/internal/gsbench"
)

func commandContextFromSignal(
	signals <-chan os.Signal,
	restoreDefaults func(),
) context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		select {
		case <-signals:
			if restoreDefaults != nil {
				restoreDefaults()
			}
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx
}

// commandContext turns the first Ctrl+C into cancellation. Optimized lock
// workloads return without their normal synchronous Stop path so process exit
// closes every tagged database session immediately. Signal defaults are
// restored at once, so a second interrupt can still terminate a stuck driver.
func commandContext() context.Context {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	return commandContextFromSignal(signals, func() {
		signal.Stop(signals)
	})
}

func main() {
	os.Exit(gsbench.RunCLI(
		commandContext(),
		os.Args[1:],
		os.Stdout,
		os.Stderr,
	))
}
