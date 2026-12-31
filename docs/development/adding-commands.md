# Adding commands

## Add a command to an existing group

Say you want `bh terraform lock-check` to verify `.terraform.lock.hcl` is committed for every root
module.

**1. Write the command** in a new file, e.g. `tasks/terraform/lock.go`:

```go
package terraform

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
)

func lockCheckCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "lock-check [ROOT]",
		Short: "Fail if any module directory is missing .terraform.lock.hcl",
		Long: "Find every directory under ROOT containing .tf files and check that\n" +
			"a dependency lock file is committed next to it.",
		Example:           "  bh terraform lock-check infra/",
		Args:              cli.Args(cobra.MaximumNArgs(1)), // bad args exit 2
		ValidArgsFunction: completeDirs,                    // Tab completes directories
		RunE: func(cmd *cobra.Command, args []string) error {
			dirs, err := ModuleDirs(dirArg(args))
			if err != nil {
				return err // unexpected error: exit 1
			}
			var missing []string
			for _, d := range dirs {
				if _, err := os.Stat(filepath.Join(d, ".terraform.lock.hcl")); err != nil {
					missing = append(missing, d)
				}
			}
			for _, d := range missing {
				fmt.Fprintln(cmd.OutOrStdout(), d) // results to stdout
			}
			if len(missing) > 0 {
				return cli.Failf("%d director(ies) without a lock file", len(missing)) // exit 1
			}
			return nil
		},
	}
}
```

**2. Register it** in the group's `Command()` in `tasks/terraform/terraform.go`:

```go
return cli.Group("terraform", "Terraform checks and plan summaries", []string{"tf"},
	fmtCheckCmd(),
	validateAllCmd(),
	planSummaryCmd(),
	lockCheckCmd(),
)
```

**3. Test it.** Put the core work in plain functions that take inputs and return values,
and test those in `tasks/terraform/terraform_test.go`. See `TestModuleDirs` for a test that builds
a temporary directory tree. Then test the command itself in `tasks/terraform/command_test.go` with
`internal/clitest`: run it with its flags and environment variables against a fake `terraform`,
and check the calls, the output and the exit code, including a usage error (exit 2). See
[Testing](architecture.md#testing).

**4. Document it** (see the checklist below).

## Add a new group

For a new tool, e.g. Helm:

1. Create `tasks/helm/helm.go`:

    ```go
    // Package helm holds Helm helpers.
    package helm

    import (
    	"github.com/spf13/cobra"

    	"github.com/ccn8-caleb/build-helpers/internal/cli"
    )

    // Command returns the `bh helm` command group.
    func Command() *cobra.Command {
    	return cli.Group("helm", "Helm chart checks", nil,
    		// lintCmd(), ...
    	)
    }
    ```

2. Add `helm.Command()` to `NewRoot` in `internal/app/app.go`.
3. Add `docs/helpers/helm.md` explaining how its commands work, and describe the new files on a page
   in `docs/codebase/`.

The group appears in `bh --help`, in shell completion and in this site's command
reference automatically.

## Conventions checklist

- **Arguments:** validate with `cli.Args(...)`. Return `cli.Usagef` for invalid input (exit 2)
  and `cli.Failf` when a check finds problems (exit 1).
- **I/O:** results to `cmd.OutOrStdout()`, progress and logs to `cmd.ErrOrStderr()`, input from
  `cmd.InOrStdin()`.
- **External tools:** call them through `execx`, passing `cmd.Context()` so Ctrl-C cancels them.
- **Flags:** give frequently used flags a short form. Don't put backticks in flag help: pflag
  treats backticked text as the value placeholder.
- **Pipeline settings:** when a flag is something a pipeline sets once for every job (a registry,
  a cluster, a service), back it with an environment variable: `cli.FlagEnv(cmd, "registry",
  "DOCKER_REGISTRY_URI")` after defining the flag. An explicit flag still wins, the variable
  satisfies `MarkFlagRequired`, and `(env NAME)` is added to the help text. Never do this for
  secrets: read those from the environment or stdin directly, so they can't end up in arguments.
- **Completion:** add a `ValidArgsFunction` for positional args, and `RegisterFlagCompletionFunc`
  or `MarkFlagFilename` / `MarkFlagDirname` for flags. Completion functions that call other tools
  must be fast and fail quietly. See `tasks/kubernetes/complete.go`.
- **Help text:** fill in `Short`, `Long` and `Example`. They're shown by `--help` and on this
  site's command reference page. In `Long`, lines indented by two spaces (or a tab) become code
  blocks on the site. Everything else appears exactly as typed, so write placeholders as you would
  for the terminal (`<registry>/<name>:<tag>`, `CI_REGISTRY_*`): `bh` escapes them for the page.
  Text between backticks still becomes code.

## Documentation checklist

The [command reference](/reference/bh/) updates itself from the code, so these are the only
manual steps:

- [ ] `Short`, `Long`, `Example` and flag help text are accurate.
- [ ] Every new package has a package comment and every declaration a doc comment; they become the
      [code reference](code-reference.md). `go test ./cmd/docs` fails on a gap.
- [ ] Every new file is described on a page of [Inside the code](../codebase/index.md), and the
      section of a file you changed still says what it does. `go test ./cmd/docs` fails on a file
      that no page names.
- [ ] `docs/helpers/<group>.md` explains how the new or changed command works: its rules, edge
      cases and output.
- [ ] Guides in `docs/guides/` are updated if a workflow changes.
- [ ] A change file under `changes/` for the changelog (don't bump the version or add a
      `CHANGELOG.md` entry yourself).
      See [Releasing](releasing.md#change-files).
- [ ] `make check` passes. It checks that every page renders and every internal link resolves,
      and that coverage stays above the floor.
