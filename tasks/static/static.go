// Package static holds helpers for static sites and PWAs deployed as plain
// files (the concatn8 apps): stamping a build for deployment and checking the
// version has a changelog entry.
package static

import (
	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
)

// Command returns the `bh static` command group.
func Command() *cobra.Command {
	return cli.Group("static", "Static site and PWA helpers (deploy stamping, version checks)", []string{"web"},
		stampCmd(),
		versionCheckCmd(),
	)
}
