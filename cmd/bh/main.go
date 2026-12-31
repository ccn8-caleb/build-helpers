// Command bh bundles CI/CD helper tasks into one binary:
//
//	bh <group> <command> [flags] [args]
//
// The command tree is assembled in internal/app.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/ccn8-caleb/build-helpers/internal/app"
	"github.com/ccn8-caleb/build-helpers/internal/cli"
)

// main builds the command tree, runs it with a context that Ctrl-C or SIGTERM
// cancels, and exits with the code [cli.Execute] returns. stop is called
// before os.Exit, which would skip a deferred call.
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := cli.Execute(ctx, app.NewRoot(), os.Stderr)
	stop()
	os.Exit(code)
}
