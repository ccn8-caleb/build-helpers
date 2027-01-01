# Architecture

The conventions every part of `bh` follows. For a walk through each file, see
[Inside the code](../codebase/index.md); to build on the code,
[Extending and reusing the code](reusing-the-code.md).

## Layout

```text
cmd/bh/            the bh binary: main() only
cmd/docs/          this documentation server (not shipped in bh)
internal/app/      assembles the root command from every task group
internal/version/  the release version and build details (bh --version)
internal/cli/      shared conventions: groups, exit codes, arg validation, completion helpers
internal/execx/    running external tools (terraform, kubectl, ...)
internal/workload/ shared by the deploy targets: which container a deploy updates, and the wait loop
internal/ci/       which CI system is running: branch, commit and pipeline number on GitLab or GitHub
internal/steps/    reporting commands that work through many directories: a line per step, output on failure
internal/report/   JSON run reports: records of commands run, appended to a file
internal/tools/    what bh knows about particular tools: safe flags, CI variables, exit codes, summary lines
internal/secrets/  a command's secrets for bh run --vals, read with vals and never shown
internal/clitest/  fake command-line tools, for testing commands
internal/runner/   running commands as timed, recorded steps: bh run, bh terraform fmt-check, validate-all and test-all
tasks/run/         bh run: any command, timed and reported
tasks/report/      bh report: reading reports (summary)
tasks/github/      bh github     (alias gh)
tasks/terraform/   bh terraform  (alias tf)
tasks/kubernetes/  bh kubernetes (alias k8s)
tasks/docker/      bh docker
tasks/ecs/         bh ecs
tasks/aca/         bh aca
tasks/static/      bh static     (alias web)
tasks/changelog/   bh changelog
tasks/align/       bh align: repositories checked against a policy
tasks/release/     bh release: push, deploy and cleanup, built from the groups above
testenv/           the real-cloud e2e tests and their scripts (the environments' Terraform is in infra-nexus)
docs/              hand-written pages for this site
tools/             repository scripts (coverage.sh: the tests with the coverage floor)
```

Each directory under `tasks/` is one group of commands for one tool. New tools get a new
directory. See [adding commands](adding-commands.md).

Groups don't import each other, with two exceptions. `tasks/align` uses `tasks/github`'s API client.
`tasks/release` exists to combine groups: it has no tool of its own, and composes the building-block
groups (`docker`, `ecs`, `aca`, `kubernetes`) into a pipeline workflow driven by environment variables.
Keep it thin: logic belongs in the building blocks, where it's usable on its own, and `release` only
decides which to call. Each deploy target has a file there, and the commands treat them all alike.
Building blocks export what it needs (`docker.ImageFlags`, `docker.NewPushCmd`, `ecs.Client`,
`ecs.AddTargetFlags`, `aca.Client`, `aca.AddGroupFlag`, `kubernetes.Client`,
`kubernetes.FetchCredentials`).
What the deploy targets share, the choice of container and the wait loop, lives in `internal/workload`.

Why container releases are built as layered groups in bh rather than a separate tool:
[decision 001](../decisions/001-ship-containers-with-layered-bh-commands.md).

Every package, function and type below has a page in the [code reference](/code/), generated from
its doc comments. See [Code reference](code-reference.md) for what's there and the rule that keeps
it complete.

## How a command runs

1. `cmd/bh/main.go` builds the command tree with `app.NewRoot()` and hands it to
   `cli.Execute`, with a context that is cancelled on Ctrl-C or `SIGTERM` (`execx.WithSignals`).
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

- `Tee(w)`: writers for both streams that also write to `w`. Use it, not two writers of your own: the two streams
  are copied at the same time, and lines would be lost.

- `Patient(w)`: for writing to the log yourself. It waits when the log is full.
- `StartWrapped(ctx, cmd, ...)`: for a command the user chose, which may not be killed halfway. The runner uses it.

The ones that run a tool for `bh` first check that the tool is on `PATH` (`terraform not found on PATH` is clearer than
an exec error), log the command as `+ terraform fmt -check ...` on stderr, and cancel with the
context.

## `internal/steps`

Commands that run tools in many directories one at a time (`bh terraform validate-all` and
`test-all` through [`internal/runner`](#internalrunner), `bh kubernetes validate`) report, as does
`bh terraform fmt-check` (one step, also through the runner), through a `steps.Reporter`, so a
passing run reads as
a line per directory instead of every tool's full output:

- `Reporter.Run(name, summary, fn)` runs one step. Unless the mode is `Verbose`, it captures what
  `fn`'s `execx` calls write by swapping `execx.Stdout` and `execx.Stderr` for the step, so steps
  must run one at a time. A passing step prints `==> <name>: ok`, with an optional note that
  `summary` picks from the output (`steps.LastLine` finds a tool's own summary line, such as
  terraform test's `Success! 3 passed`). A failing step prints `==> <name>: FAILED` and the
  step's whole output, indented, plus the error when it isn't the tool's own exit.
- `steps.ModeFor(verbose, ci.Detect(nil))` picks the mode: `Verbose` for `-v` (stream everything,
  as before), `GitHub` in GitHub Actions (a passing step's output inside a collapsed
  `::group::`, failures as in quiet), `Quiet` otherwise.

- `Reporter.RunTimed(name, pass, summary, fn)` is `Run` for `bh run`: the lines carry the duration
  and the exit code (`==> plan: FAILED (exit 1) in 0.9s`, with the signal's name when one ended
  it), `summary` returns the note itself, and `Verbose` prints a header, streams the output and
  keeps its last 64 KiB for `summary`. `pass` maps exit codes that count as passing to the word
  shown instead of `ok` (`{2: "changes"}` for `terraform plan -detailed-exitcode`). It returns a
  `steps.Result` (duration, output, error, status) for the run's record. With `LiveAfter` and `LiveSize`, it stops
  holding the output of a step that runs long or writes a lot, and shows it as it comes.

The status lines match `bh kubernetes rollout-wait`'s, which groups its parallel output itself
with `execx.Combined`.

## `internal/ci`

`ci.Detect` reports the CI platform (`gitlab`, `github`, or local) and its branch, commit and
pipeline number, from `GITLAB_CI`/`CI_*` or `GITHUB_ACTIONS`/`GITHUB_*`. Commands use it so they
behave the same on either platform and fall back to the git checkout locally. `ci.Slug` applies
GitLab's `CI_COMMIT_REF_SLUG` rules to a branch name.

## `internal/report`

The records `bh run` writes with `--report` ([format](../helpers/run.md#reports)).
`report.Append` reads the file, adds records and replaces it in one rename. A finished record takes the place of the
`unfinished` one from when its command started. `Append` refuses a file that
isn't a report of its schema. `report.CommandWords` is the only way a command line gets into a
record: it keeps the program, leading plain words, flag names and the values of flags known to
be safe for the tools it knows ([`internal/tools`](#internaltools)), and counts what it leaves out.
A change to the fields that isn't only an addition needs a new `report.Schema`.

## `internal/runner`

What `bh run` does with a command, for any bh command that runs tools in steps
([decision 004](../decisions/004-wrap-tools-with-bh-run.md)). A `runner.Runner` holds a
`steps.Reporter`, the CI context, stdin and the report file; `Runner.Step(ctx, name, dir, cmds...)`
runs one or more commands as one `RunTimed` step, stopping at the first that doesn't pass, and
records each command that ran, all under one run ID. `Echo` prints each command line first, as
`execx` does, for steps of several commands (`bh terraform validate-all` and `test-all`: init,
then validate or test).
`ReportErr` says whether a record was lost, which should fail the command. `Runner.Work` does the same for
something `bh` does itself with a tool whose output mustn't be shown, such as reading secrets.

## `internal/secrets`

Reads a command's secrets with `vals`, for `bh run --vals`
([decision 006](../decisions/006-read-secrets-with-vals-in-bh-run.md)). `bh` has no code for any store: `vals`
knows them, and signs in to them. `secrets.Load` returns a `Set`; give its `Env` to the runner's `Vars`, and set
the runner's `Withhold`, so the command's output is thrown away. For the known
messages to look for in it, use only what `Set.Tellable` returns. `Set.CheckStrength` refuses plainly weak
secrets, and is for the caller to run before it uses them. Nothing that came from a store or from `vals`
may be in an error, a log or a record: only names, and `bh`'s own words.

## `internal/tools`

One table of what `bh` knows about particular tools: which flags are safe to record, the variables to
set in CI, the exit code that means "changes", and how to read summary lines. `report` and `runner`
both read it, so teaching `bh` a tool is
[one entry](../codebase/steps-and-reports.md#internaltools). A tool that isn't in it still works, with
nothing assumed.

## Input and output conventions

- Results meant for piping (summaries, findings, comment URLs) go to **stdout** via
  `cmd.OutOrStdout()`. Progress, tool logs and errors go to **stderr**.
- Stdin is read via `cmd.InOrStdin()`.
- Following these keeps commands testable: tests swap the writers instead of touching the real
  stdout.

## Testing

`go test ./...` runs every test. `make check` runs `go vet` and `tools/coverage.sh`, which is the
same test run with a coverage profile; CI runs it too. Tests come in three layers:

- **Logic:** plain functions with plain tests: plan classification, image rules, registry
  detection, login plans, generated tags, rollout progress. `internal/cli` covers exit codes,
  suggestions, environment fallbacks and every completion script; `internal/ci`, platform
  detection and GitLab's slug rules.
- **Clients:** the ECS, Container Apps and Kubernetes clients take a `Run` function, and their
  tests replace it with an in-memory fake of `aws`, `az` or `kubectl` that steps through states
  (a revision provisioning, then failing). `comment` runs against a fake GitHub API via `httptest`.
- **Commands:** `*/command_test.go` runs each command the way a pipeline does, through Cobra and
  `cli.Execute`: flags, environment variables, stdin, stdout, stderr and the exit code. The
  external tools are fakes from [`internal/clitest`](/code/internal/clitest/): shell scripts on a
  `PATH` that holds nothing else, which answer with canned output and record every call. A
  command can't reach a real cloud CLI, and a tool a test didn't fake fails as missing.
- `cmd/docs`: every docs page and every reference page renders, and every internal link and
  `#anchor` on the site resolves. See [docs site](docs-site.md).

A command test reads like a pipeline step:

```go
env := clitest.New(t) // clean environment; PATH has only the fakes
env.Set("CONTAINER_GROUP", "rg")
env.On("az", clitest.Reply{Stdout: appJSON, Once: true}, "containerapp show")
r := env.Run(Command(), "aca", "deploy", "-a", "myapp-api", "-i", "reg/api:new")
env.Expect(r, 0)
env.MustCall("az", "containerapp update", "--image reg/api:new")
```

Tests that use `clitest` change the process environment, so they can't use `t.Parallel`, and the
fakes need a POSIX shell (Linux or macOS).

### Coverage floor

`tools/coverage.sh` fails when total statement coverage drops below the number in
`tools/coverage-floor`. When a change raises coverage, raise the floor with it; don't lower it to
let a change through. Not unit-tested, on purpose: `cmd/bh` (`main`), the docs server's watch
and rebuild loop, and `testenv/cmd/baoenv`'s calls to OpenBao and `az login`. The
[real-cloud tests](../guides/reference-environments.md) cover `bh release` against real
services.

## Dependencies

| Module | Used by | Why |
| --- | --- | --- |
| `github.com/spf13/cobra` (+ `pflag`) | `bh` | Commands, GNU-style flags, help, completion |
| `github.com/yuin/goldmark` | `cmd/docs` only | Markdown rendering for this site |
| `github.com/hashicorp/hcl/v2` | `bh terraform coverage` | Reading `.tf` and `.tftest.hcl` files: Terraform's own parser |
| `sigs.k8s.io/yaml` | `bh kubernetes validate --crd`, `bh align` | Reading CustomResourceDefinitions and workflows: the YAML-to-JSON conversion Kubernetes itself uses |
| `golang.org/x/mod` | `bh align` | Comparing versions |

Everything else is the standard library. `go.mod` targets Go 1.26, the oldest Go release that
still gets security fixes. CI installs exactly the `go.mod` version, so it proves bh builds with
the oldest Go it supports; people who `go install` it build with their own. Raise it when a
release drops out of support or a dependency's fix needs it. Check dependencies
with `govulncheck ./...` when adding or upgrading one.
