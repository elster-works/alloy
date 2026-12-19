// Command alloy is the Alloy API server.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/elster-works/alloy/server/internal/env"
	"github.com/elster-works/alloy/server/internal/logx"
	"github.com/elster-works/alloy/server/internal/server"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "alloy:", err)
		os.Exit(1)
	}
}

func run() error {
	e, err := env.Load()
	if err != nil {
		return err
	}
	log := logx.New(e.LogJSON)
	// Runs after app.Close, so the shutdown's own lines are written too.
	defer logx.Flush(log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	app, err := server.New(ctx, e, log)
	if err != nil {
		return err
	}
	defer app.Close()
	return app.Run(ctx)
}
