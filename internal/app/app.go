// Package app assembles the `ci` root command. It is shared by the ci
// binary and the docs server, which generates the command reference from
// the same tree.
package app

import (
	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
	"github.com/ccn8-caleb/build-helpers/tasks/github"
	"github.com/ccn8-caleb/build-helpers/tasks/kubernetes"
	"github.com/ccn8-caleb/build-helpers/tasks/terraform"
)

// NewRoot builds the root `ci` command with every task group attached.
// To add a group, create tasks/<name>/ and add its Command() here.
func NewRoot(version string) *cobra.Command {
	root := cli.Group("ci", "CI/CD helper tasks", nil,
		github.Command(),
		terraform.Command(),
		kubernetes.Command(),
	)
	root.Version = version
	root.Long = `CI/CD helper tasks, grouped by tool.

Enable shell completion with, for example:
  source <(ci completion bash)        # bash
  ci completion zsh > "${fpath[1]}/_ci"  # zsh
  ci completion fish | source         # fish
Run 'ci completion <shell> --help' for persistent setup instructions.`
	return root
}
