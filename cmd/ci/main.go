// Command ci bundles CI/CD helper tasks into one binary:
//
//	ci <group> <command> [flags] [args]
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

// version is set at build time: -ldflags "-X main.version=v1.2.3".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := cli.Execute(ctx, app.NewRoot(version), os.Stderr)
	stop()
	os.Exit(code)
}
