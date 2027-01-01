# Foundations

The entry point, and the small packages that every command is built on. None of them knows about any
particular tool, apart from the CI systems `internal/ci` reads.

## cmd/bh

`cmd/bh/main.go` is the whole program: `main` creates a context that Ctrl-C and `SIGTERM` cancel
([`execx.WithSignals`](/code/internal/execx/#func-withsignals)), runs the command tree with it, and exits with the code it gets back. Because every external tool is
started with that context, stopping `bh` stops the tool too.

## internal/app

`internal/app/app.go` has one function, [`NewRoot`](/code/internal/app/#func-newroot). It calls each
group's `Command()` and puts the results under a root command with the version and the help text.

It's a package of its own, rather than part of `main`, because two programs need the same tree: `bh`
runs it, and the [docs server](docs-server.md) reads it to generate the command reference.

`internal/app/app_test.go` checks that groups are attached and that `--version` starts with the
release's version.

## internal/cli

The rules every command follows, on top of [Cobra](https://github.com/spf13/cobra).

### `internal/cli/cli.go`

**Errors that choose the exit code.** A command returns an error, and its type decides how `bh`
exits:

| Return | Type | Exit |
| --- | --- | --- |
| [`Usagef`](/code/internal/cli/#func-usagef) | `UsageError`: it was called wrong | `2` |
| [`Failf`](/code/internal/cli/#func-failf) | `ExitError` with code 1: it ran, and found a problem | `1` |
| `&ExitError{Code: n}` | `bh run` uses this to pass a tool's own exit code on | `n` |
| Any other error | Something unexpected | `1` |

**[`Group`](/code/internal/cli/#func-group)** builds a parent command such as `bh docker`. It changes
three things Cobra does by default:

- An unknown subcommand is an error with suggestions. Cobra would print help and exit `0`, so a typo
  in a pipeline would pass.
- It sets the `PersistentPreRunE` hook that fills in and checks flags (below).
- Tab completion offers subcommands only, not file names.

Cobra runs only the *nearest* such hook. A command that sets its own `PersistentPreRunE` turns this
one off for itself, so don't.

**[`Args`](/code/internal/cli/#func-args)** wraps Cobra's argument validators so that a wrong number
of arguments exits `2` rather than `1`.

**`NoFileCompletions` and `FixedCompletions`** are the two completions most flags need: nothing, or a
fixed list.

**[`Execute`](/code/internal/cli/#func-execute)** runs the tree. It turns off Cobra's own error and
usage printing, runs the command, and hands the error to `exitCode`, which prints it once as
`<command path>: <message>` and returns the code. An error with an empty message prints nothing, for
commands that have already said what's wrong.

### `internal/cli/env.go`

Lets a pipeline set a flag once, as an environment variable.
[`FlagEnv`](/code/internal/cli/#func-flagenv) records the variable's name on the flag and adds
`(env NAME)` to its help. It panics if the flag doesn't exist, since that's a mistake in the code
that any test of the command catches.

Before each command runs, `prepareFlags` does two things in this order:

1. `applyFlagEnv` sets every flag that wasn't given and whose variable isn't empty. An explicit flag
   always wins.
2. It checks required flags and flag groups. This comes second so that a variable can satisfy a
   required flag, and it's done here because Cobra's own check would exit `1`.

`LookupEnv` is a variable so that tests can replace it.

### Tests

`internal/cli/cli_test.go` covers exit codes, suggestions and every shell's completion script;
`internal/cli/env_test.go` covers precedence, required flags and values that don't parse.

## internal/execx

`internal/execx/execx.go` is how commands run external tools. Every function starts in `command`,
which checks the tool is on `PATH`, logs the command line to stderr as `+ aws ecs ...`, and ties the
process to the context. Each ends with `result`, which explains an error when `bh` itself stopped the
tool. They differ in where the tool's output goes:

| Function | Tool's stdout | Tool's stderr | Use it for |
| --- | --- | --- | --- |
| [`Run`](/code/internal/execx/#func-run) | `Stdout` | `Stderr` | A tool whose output is the result |
| [`RunLog`](/code/internal/execx/#func-runlog) | `Stderr` | `Stderr` | A tool whose output is only progress |
| [`RunInput`](/code/internal/execx/#func-runinput) | `Stderr` | `Stderr` | The same, with stdin: the way to pass a secret, since arguments are logged |
| [`Output`](/code/internal/execx/#func-output) | Returned | `Stderr` | Reading a tool's answer |
| [`Combined`](/code/internal/execx/#func-combined) | Returned, mixed | Returned, mixed | Tools running in parallel |

[`Tee`](/code/internal/execx/#func-tee) gives the writers for a caller that also wants a copy of both streams, such as
the end of the output for a summary. A command's two streams are copied at the same time, so two plain writers to one
buffer would lose lines. `Tee` uses one writer, and so one pipe, when both streams go to the same place
(`samePlace`: one buffer, or one terminal or pipe as with `2>&1`), and a `lockedWriter` for the copy when they don't.
[`Patient`](/code/internal/execx/#func-patient) is for writing to the log: it waits when the log can't take more
right now, where a plain write would drop the rest.

`Stdout` and `Stderr` are package variables. Tests replace them, and so does
[`internal/steps`](steps-and-reports.md#internalsteps) to capture a step's output. They belong to the
whole process, so steps can't run at the same time.

**Stopping a tool.** When the context ends (a time limit, Ctrl-C), the tool is told to stop, and killed if
it's still there after 10 seconds (`grace`). Many tools are scripts around another program: `az` starts
Python. Stopping only the script would leave that program working, and `bh` waiting for its output. So
in a CI job each tool gets a process group of its own, and the whole group is stopped
(`internal/execx/group_unix.go`). In a terminal it stays in the terminal's group, because a tool outside it
is suspended when it asks for a password or an MFA code. There `bh` stops the tool itself and stops
waiting for the rest. `internal/execx/group_other.go` is for systems without process groups.

### `internal/execx/wrapped.go`

Runs a command that `bh`'s user chose, for `bh run` and the runner. Unlike a tool that `bh` calls for its own ends, it
can be halfway through something, so there's no fixed time to stop.
[`StartWrapped`](/code/internal/execx/#func-startwrapped) starts it and returns the function that waits for it:

1. Each stream goes through a pipe that `copy` reads, and `copy` notes when something last came. Output that
   isn't to be shown is read too, and dropped: it shows that the command is alive.
2. `wait` is a loop around what can happen: the command exits, its output ends, the context ends, or a tick of the
   clock. It's done when the command has exited and nothing holds its output any more.
3. When the context ends, `tell` passes the signal on. Who gets which one is in `StartWrapped`'s comment, and
   matters: a second signal makes terraform quit without saving, and one to its providers breaks the change they're
   making.
4. From then on, each tick checks how long the command has been silent. After
   [`Stopping.Grace`](/code/internal/execx/#type-stopping) it's killed, with its group.

[`WatchParent`](/code/internal/execx/#func-watchparent) is for GitHub, which signals only the step's shell. It ends the
context when the process that started `bh` is gone (`ShellGone`), unless `bh` was put in the background with `&`. `main`
uses it in GitHub Actions only.

`WithSignals` makes the context that Ctrl-C and `SIGTERM` end, with the signal as its cause (`Signalled`), which
`interrupted` reads.

`internal/execx/wrapped_test.go` stops scripts in each of these ways, and has them count the signals they get.
`internal/execx/patient_test.go` fills a pipe that doesn't wait.

### `internal/execx/memory.go`

[`MemoryKills`](/code/internal/execx/#func-memorykills) reads how many programs Linux has killed for lack of memory in
`bh`'s control group, which is the container in a container. Without that count (another system, or version 1 of
control groups) it says so, and `bh` keeps quiet about memory. `internal/execx/memory_test.go` gives it files of its own.

`internal/execx/execx_test.go` runs each function with a real shell, and `internal/execx/stop_test.go`
stops a script that started another program.

## internal/ci

`internal/ci/ci.go` hides the difference between GitLab CI/CD and GitHub Actions.

- [`Detect`](/code/internal/ci/#func-detect) returns an [`Env`](/code/internal/ci/#type-env): the
  platform, branch, commit, pipeline number, job and URL. On a GitHub pull request it uses
  `GITHUB_HEAD_REF`, because `GITHUB_REF_NAME` is `123/merge` there. Outside CI, `Platform` is
  `Local` and the rest is empty. It takes the function that reads variables, so a test can pass a map.
- [`Slug`](/code/internal/ci/#func-slug) makes a branch name safe for a tag, by the same rules as
  GitLab's `CI_COMMIT_REF_SLUG`, so the two always match.
- `runURL` builds the link to a GitHub run.

To support another CI system, add a constant and a `case` in `Detect`. `internal/ci/ci_test.go`
covers both platforms and the slug rules.

## internal/version

`internal/version/version.go` holds [`Version`](/code/internal/version/#constants), the only place
the release number is written, and `Stage` (`alpha`).

[`Build`](/code/internal/version/#func-build) reads what Go stamps into a binary, which depends on how
it was built, so `fromBuildInfo` tries three sources in turn: the commit recorded by `go build` in a
checkout, the commit inside a pseudo-version (`go install ...@development`), then a release tag
(`go install ...@v0.2.0`). [`Label`](/code/internal/version/#func-label) formats the result for
`bh --version`, and `LabelFor` does it for a commit passed in, which the docs export needs because
`go run` stamps nothing.

`internal/version/version_test.go` checks the formats, and that the newest entry in `CHANGELOG.md` is
for this version.

## internal/workload

What the three deploy targets share, so that they behave the same way everywhere.

### `internal/workload/workload.go`

[`PickContainer`](/code/internal/workload/#func-pickcontainer) chooses which container gets the new
image. That's the one named by `--container`, or the only one, or the one named like the service.
Anything else is an error that lists the choices, before anything has changed.

### `internal/workload/wait.go`

A [`Waiter`](/code/internal/workload/#type-waiter) is the wait loop of every deploy, scaling and
Kubernetes Job. A package fills in what it looks at, and
[`Wait`](/code/internal/workload/#func-waiter-wait) does the rest:

| Field | What the package provides |
| --- | --- |
| `Check` | One look at the rollout: a [`State`](/code/internal/workload/#type-state) (in progress, completed or failed) and a line of text. An error means it couldn't look |
| `Watch` | Optional. Looks for something that will never succeed, such as an image that can't be pulled, and returns the reason to stop now |
| `Explain` | Optional. Logs why it failed. It needs a timeout of its own, because the wait's context may be the thing that ended |

`Wait` logs the text only when it changes. It ends in one of five ways:

| What happened | Error | Explained |
| --- | --- | --- |
| The state is completed | None | No |
| The state is failed | The text | Yes |
| `Watch` gave a reason | The reason, with the text | Yes |
| The context ended | "gave up waiting", with the last text | Yes |
| `Check` failed 5 times in a row (`maxFailedReads`) | The last of those errors | No |

Fewer failures than that are logged and tried again at the next check, because a cloud's API can be away for a
moment while the rollout goes well. Something that doesn't exist fails every time as well, so each package reads
its target once before it waits: a mistyped name then fails at once.

[`Once`](/code/internal/workload/#type-once) prints a line the first time only, for problems that every
check finds again. [`FatalReasons`](/code/internal/workload/#variables) lists the container states that
don't fix themselves, for the two targets that run on Kubernetes underneath.

### Tests

`internal/workload/workload_test.go` has a case for each way to pick a container, and
`internal/workload/wait_test.go` one for each way a wait can end.
