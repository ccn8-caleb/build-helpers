// Package align is `bh align`: it compares a set of GitHub repositories
// with a written policy, and says where they've drifted from it.
//
// The policy is data, kept outside bh: which repositories it covers
// (projects.json) and what's expected of them (rules.json). bh holds only
// the kinds of check a rule can use (see [Check]). [LoadPolicy] reads the
// policy strictly, [Run] checks the repositories through GitHub's REST API,
// reading only, and the [Report] prints as text, markdown or JSON.
package align

import (
	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
)

// Command returns the `bh align` command group.
func Command() *cobra.Command {
	return cli.Group("align", "Check that repositories follow a shared policy", nil,
		checkCmd(),
		initCmd(),
	)
}
