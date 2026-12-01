# Architecture

## Layout

```text
cmd/bh/            the bh binary: main() only
cmd/docs/          this documentation server (not shipped in bh)
internal/app/      assembles the root command from every task group
internal/version/  the release version and build details (bh --version)
internal/cli/      shared conventions: groups, exit codes, arg validation, completion helpers
internal/execx/    running external tools (terraform, kubectl, ...)
tasks/github/      bh github     (alias gh)
tasks/terraform/   bh terraform  (alias tf)
tasks/kubernetes/  bh kubernetes (alias k8s)
docs/              hand-written pages for this site
tools/             repository scripts (release-tag.sh: the release tag and version gate)
```

Each directory under `tasks/` is one group of commands for one tool. New tools get a new
directory. See [adding commands](adding-commands.md).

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

Cobra's own error and usage printing is turned off (`SilenceErrors`, `SilenceUsage`), so every
error looks the same and the full help text isn't dumped after runtime failures.

## `internal/cli`

| Function | Purpose |
| --- | --- |
| `Group(use, short, aliases, subcommands...)` | Builds a parent command. An unknown subcommand is a usage error with "did you mean" suggestions, not Cobra's default of printing help and exiting `0` |
| `Args(validator)` | Wraps a Cobra arg validator (`cobra.NoArgs`, `cobra.MinimumNArgs(1)`, ...) so failures exit `2` |
| `Usagef`, `Failf`, `ExitError` | Errors that pick the exit code |
| `FixedCompletions(choices...)`, `NoFileCompletions` | Completion helpers for flags and args |
| `Execute(ctx, root, stderr)` | Runs the tree and returns the exit code |

## `internal/execx`

Commands never call `os/exec` directly. They use:

- `Run(ctx, dir, name, args...)`: streams the tool's stdout and stderr to the log.
- `Output(...)`: captures stdout (e.g. `terraform show -json`) and streams stderr.
- `Combined(...)`: captures both, interleaved. Used when several tools run in parallel, so each
  one's output can be printed as a block.

All three first check that the tool is on `PATH` (`terraform not found on PATH` is clearer than
an exec error), log the command as `+ terraform fmt -check ...` on stderr, and cancel with the
context.

## Input and output conventions

- Results meant for piping (summaries, findings, comment URLs) go to **stdout** via
  `cmd.OutOrStdout()`. Progress, tool logs and errors go to **stderr**.
- Stdin is read via `cmd.InOrStdin()`.
- Following these keeps commands testable: tests swap the writers instead of touching the real
  stdout.

## Testing

`go test ./...` (or `make check`, which also runs `go vet`) covers:

- `internal/cli`: exit codes for every error type, suggestions, generating every completion script.
- Each task package: its pure logic (plan classification, image rules, workload name
  normalisation, `GITHUB_OUTPUT` formatting) and, for `comment`, a fake GitHub API via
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
