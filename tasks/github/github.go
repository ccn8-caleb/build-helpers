// Package github holds GitHub Actions helpers: step outputs, job
// summaries and PR comments.
package github

import (
	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
)

// Command returns the `bh github` command group.
func Command() *cobra.Command {
	return cli.Group("github", "GitHub Actions helpers (outputs, summaries, PR comments)", []string{"gh"},
		kvFileCmd("output", "GITHUB_OUTPUT", "Set step outputs: KEY=VALUE ..."),
		kvFileCmd("env", "GITHUB_ENV", "Export env vars to later steps: KEY=VALUE ..."),
		summaryCmd(),
		commentCmd(),
	)
}
