// Package app assembles the `bh` root command. It is shared by the bh
// binary and the docs server, which generates the command reference from
// the same tree.
package app

import (
	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
	"github.com/ccn8-caleb/build-helpers/internal/version"
	"github.com/ccn8-caleb/build-helpers/tasks/aca"
	"github.com/ccn8-caleb/build-helpers/tasks/align"
	"github.com/ccn8-caleb/build-helpers/tasks/changelog"
	"github.com/ccn8-caleb/build-helpers/tasks/docker"
	"github.com/ccn8-caleb/build-helpers/tasks/ecs"
	"github.com/ccn8-caleb/build-helpers/tasks/github"
	"github.com/ccn8-caleb/build-helpers/tasks/kubernetes"
	"github.com/ccn8-caleb/build-helpers/tasks/release"
	"github.com/ccn8-caleb/build-helpers/tasks/report"
	"github.com/ccn8-caleb/build-helpers/tasks/run"
	"github.com/ccn8-caleb/build-helpers/tasks/static"
	"github.com/ccn8-caleb/build-helpers/tasks/terraform"
)

// NewRoot builds the root `bh` command with every task group attached.
// To add a group, create tasks/<name>/ and add its Command() here.
func NewRoot() *cobra.Command {
	root := cli.Group("bh", "CI/CD helper tasks", nil,
		run.Command(),
		report.Command(),
		github.Command(),
		terraform.Command(),
		kubernetes.Command(),
		docker.Command(),
		ecs.Command(),
		aca.Command(),
		release.Command(),
		static.Command(),
		changelog.Command(),
		align.Command(),
	)
	root.Version = version.Label()
	root.Long = `CI/CD helper tasks, grouped by tool.

Enable shell completion with, for example:
  source <(bh completion bash)        # bash
  bh completion zsh > "${fpath[1]}/_bh"  # zsh
  bh completion fish | source         # fish
Run 'bh completion <shell> --help' for persistent setup instructions.`
	return root
}
