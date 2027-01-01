// Command bh bundles CI/CD helper tasks into one binary:
//
//	bh <group> <command> [flags] [args]
//
// The command tree is assembled in internal/app.
package main

import (
	"context"
	"os"

	"github.com/ccn8-caleb/build-helpers/internal/app"
	"github.com/ccn8-caleb/build-helpers/internal/ci"
	"github.com/ccn8-caleb/build-helpers/internal/cli"
	"github.com/ccn8-caleb/build-helpers/internal/execx"
)

// main builds the command tree, runs it with a context that Ctrl-C or SIGTERM
// cancels, and exits with the code [cli.Execute] returns. stop is called
// before os.Exit, which would skip a deferred call.
func main() {
	ctx, unwatch := context.Background(), func() {}
	if ci.Detect(nil).Platform == ci.GitHub {
		ctx, unwatch = execx.WatchParent(ctx)
	}
	ctx, stop := execx.WithSignals(ctx)
	code := cli.Execute(ctx, app.NewRoot(), os.Stderr)
	stop()
	unwatch()
	os.Exit(code)
}
