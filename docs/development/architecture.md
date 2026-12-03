# Architecture

## Layout

```text
cmd/bh/            the bh binary: main() only
cmd/docs/          this documentation server (not shipped in bh)
internal/app/      assembles the root command from every task group
internal/version/  the release version and build details (bh --version)
internal/cli/      shared conventions: groups, exit codes, arg validation, completion helpers
internal/execx/    running external tools (terraform, kubectl, ...)
internal/workload/ rules shared by the deploy targets (which container a deploy updates)
internal/ci/       which CI system is running: branch, commit and pipeline number on GitLab or GitHub
tasks/github/      bh github     (alias gh)
tasks/terraform/   bh terraform  (alias tf)
tasks/kubernetes/  bh kubernetes (alias k8s)
tasks/docker/      bh docker
tasks/ecs/         bh ecs
tasks/aca/         bh aca
tasks/static/      bh static     (alias web)
tasks/release/     bh release: push, deploy and cleanup, built from the groups above
testenv/           reference environments (Terraform for AWS and Azure) and the real-cloud e2e tests
docs/              hand-written pages for this site
tools/             repository scripts (release-tag.sh: the release tag and version gate)
```

Each directory under `tasks/` is one group of commands for one tool. New tools get a new
directory. See [adding commands](adding-commands.md).

`tasks/release` is the exception: it has no tool of its own, and composes the building-block groups
(`docker`, `ecs`, `aca`, `kubernetes`) into a pipeline workflow driven by environment variables. Keep it thin: logic
belongs in the building blocks, where it's usable on its own, and `release` only decides which to
call. Building blocks export what it needs (`docker.ImageFlags`, `docker.NewPushCmd`, `ecs.Client`,
`ecs.AddTargetFlags`, `aca.Client`, `aca.AddGroupFlag`, `kubernetes.Client`, `kubernetes.FetchCredentials`).
Rules the deploy targets share, like which container a deploy updates, live in `internal/workload`.

Why container releases are built as layered groups in bh rather than a separate tool:
[decision 001](../decisions/001-ship-containers-with-layered-bh-commands.md).

Every package, function and type below has a page in the [code reference](/code/), generated from
its doc comments. See [Code reference](code-reference.md) for what's there and the rule that keeps
it complete.

## How a command runs

1. `cmd/bh/main.go` builds the command tree with `app.NewRoot(version)` and hands it to
   `cli.Execute`, with a context that is cancelled on Ctrl-C or `SIGTERM`.
2. [Cobra](https://github.com/spf13/cobra) parses the arguments, finds the command, parses its
   flags and validates its positional arguments.
3. The command's `RunE` does the work and returns an error, or `nil`.
4. `cli.Execute` turns that error into an [exit code](../index.md#exit-codes) and prints it once,
   prefixed with the command path:

| Returned error | Exit | Printed as |
| --- | --- | --- |
| `nil` | `0` | (nothing) |
| `cli.Usagef(...)`, a bad flag, failed `cli.Args` validation, unknown subcommand | `2` | `bh tf plan-summary: <message>` |
| `cli.Failf(...)` / `*cli.ExitError` | `1` (or `ExitError.Code`) | `bh tf fmt-check: <message>` |
| Any other error | `1` | `bh gh comment: <error>` |

The same group hook checks required flags and flag groups itself, so a missing `--registry` is
exit `2` like any other usage error (Cobra's own check would exit `1`).

Cobra's own error and usage printing is turned off (`SilenceErrors`, `SilenceUsage`), so every
error looks the same and the full help text isn't dumped after runtime failures.

## `internal/cli`

| Function | Purpose |
| --- | --- |
| `Group(use, short, aliases, subcommands...)` | Builds a parent command. An unknown subcommand is a usage error with "did you mean" suggestions, not Cobra's default of printing help and exiting `0` |
| `Args(validator)` | Wraps a Cobra arg validator (`cobra.NoArgs`, `cobra.MinimumNArgs(1)`, ...) so failures exit `2` |
| `FlagEnv(cmd, flag, env)` | Lets a flag fall back to an environment variable. Applied by every group's `PersistentPreRunE`, before required flags are checked; adds `(env NAME)` to the help |
| `Usagef`, `Failf`, `ExitError` | Errors that pick the exit code |
| `FixedCompletions(choices...)`, `NoFileCompletions` | Completion helpers for flags and args |
| `Execute(ctx, root, stderr)` | Runs the tree and returns the exit code |

## `internal/execx`

Commands never call `os/exec` directly. They use:

- `Run(ctx, dir, name, args...)`: streams the tool's stdout and stderr.
- `RunLog(...)`: streams both to stderr, for commands whose stdout is reserved for results
  (`bh docker push` prints only the pushed references).
- `RunInput(ctx, dir, stdin, ...)`: `RunLog` with stdin, for handing a tool a secret
  (`docker login --password-stdin`) instead of putting it in the logged arguments.
- `Output(...)`: captures stdout (e.g. `terraform show -json`) and streams stderr.
- `Combined(...)`: captures both, interleaved. Used when several tools run in parallel, so each
  one's output can be printed as a block.

All of them first check that the tool is on `PATH` (`terraform not found on PATH` is clearer than
an exec error), log the command as `+ terraform fmt -check ...` on stderr, and cancel with the
context.

## `internal/ci`

`ci.Detect` reports the CI platform (`gitlab`, `github`, or local) and its branch, commit and
pipeline number, from `GITLAB_CI`/`CI_*` or `GITHUB_ACTIONS`/`GITHUB_*`. Commands use it so they
behave the same on either platform and fall back to the git checkout locally. `ci.Slug` applies
GitLab's `CI_COMMIT_REF_SLUG` rules to a branch name.

## Input and output conventions

- Results meant for piping (summaries, findings, comment URLs) go to **stdout** via
  `cmd.OutOrStdout()`. Progress, tool logs and errors go to **stderr**.
- Stdin is read via `cmd.InOrStdin()`.
- Following these keeps commands testable: tests swap the writers instead of touching the real
  stdout.

## Testing

`go test ./...` (or `make check`, which also runs `go vet`) covers:

- `internal/cli`: exit codes for every error type, suggestions, environment fallbacks, generating
  every completion script. `internal/ci`: platform detection and GitLab's slug rules.
- Each task package: its pure logic (plan classification, image rules, workload name
  normalisation, `GITHUB_OUTPUT` formatting, registry detection, login plans, generated tags) and, for `comment`, a fake GitHub API via
  `httptest`.
- `cmd/docs`: every docs page and every reference page renders, and every internal link and
  `#anchor` on the site resolves. See [docs site](docs-site.md).

Commands that need real infrastructure (`rollout-wait`, the actual `terraform` calls) are thin
wrappers over `execx`, and their logic is split into testable functions.

## Dependencies

| Module | Used by | Why |
| --- | --- | --- |
| `github.com/spf13/cobra` (+ `pflag`) | `bh` | Commands, GNU-style flags, help, completion |
| `github.com/yuin/goldmark` | `cmd/docs` only | Markdown rendering for this site |

Everything else is the standard library. `go.mod` targets Go 1.22, so it builds with both the
system Go 1.22 and Go 1.27.
