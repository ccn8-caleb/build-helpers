# The codebase, file by file

These pages walk through every file in the repository: what it's for, what each part of it does,
and why it's built that way. Read them to change `bh`, to
[reuse a piece of it](../development/reusing-the-code.md), or to check how something works.

They sit between two other sets of pages:

| To find out | Read |
| --- | --- |
| What a command does, with its rules and output | [How the helpers work](../helpers/release.md) and the [command reference](/reference/bh/) |
| **Which file does what, and how the parts work together** | **These pages** |
| One function, type or constant, with its signature | The [code reference](/code/), generated from the source |

## Start here

You need [Go](https://go.dev/dl/) 1.26 or newer, `git`, and Linux or macOS for the tests, whose
fake tools are shell scripts. No cloud account, and none of the tools `bh` calls, are needed.

```sh
git clone https://github.com/ccn8-caleb/build-helpers.git
cd build-helpers
make build      # bin/bh
make check      # go vet, then every test with the coverage floor
make docs       # this site, on http://localhost:6060
```

## The repository at a glance

```text
cmd/bh  ─────►  internal/app  ─────►  tasks/<group>  ─────►  internal/...
main()          the command tree      one package per tool   shared code
```

Dependencies only point to the right:

- **`internal/`** never imports `tasks/`.
- **A task group** imports `internal/`, and no other group, with two exceptions. `tasks/release` is
  there to combine `docker`, `ecs`, `aca` and `kubernetes`, and `tasks/align` uses `tasks/github`'s
  API client.
- **`internal/app`** is the only package that knows every group.

So apart from those five, you can change or delete a group without touching another one.

## Which page covers what

In a good order for reading:

| Page | Covers |
| --- | --- |
| [Foundations](foundations.md) | `cmd/bh`, `internal/app`, `internal/cli`, `internal/execx`, `internal/ci`, `internal/version`, `internal/workload` |
| [Steps, runs and reports](steps-and-reports.md) | `internal/steps`, `internal/tools`, `internal/report`, `internal/runner`, `tasks/run`, `tasks/report` |
| [Images and releases](images-and-releases.md) | `tasks/docker`, `tasks/release` |
| [Deploy targets](deploy-targets.md) | `tasks/ecs`, `tasks/aca`, and the deploy half of `tasks/kubernetes` |
| [Kubernetes checks and Jobs](kubernetes-checks.md) | The other half of `tasks/kubernetes` |
| [Terraform and GitHub](terraform-and-github.md) | `tasks/terraform`, `tasks/github` |
| [Repository alignment](align.md) | `tasks/align` |
| [Changelogs and static sites](changelog-and-static.md) | `tasks/changelog`, `tasks/static` |
| [The docs site](docs-server.md) | `cmd/docs` |
| [Tests, scripts and workflows](tests-and-tooling.md) | `internal/clitest`, `testenv`, `tools`, `Makefile`, `.github` |

## One command from start to finish

What happens on `bh ecs deploy -c prod -s api -i registry/api:v2`:

1. `main` in `cmd/bh/main.go` makes a context that Ctrl-C cancels, builds the command tree with
   [`app.NewRoot`](/code/internal/app/#func-newroot), and passes both to
   [`cli.Execute`](/code/internal/cli/#func-execute).
2. Cobra finds `ecs`, then `deploy`, and parses the flags. A bad flag stops here, with exit `2`.
3. The hook that [`cli.Group`](/code/internal/cli/#func-group) put on the group fills flags that
   weren't given from their environment variables, then checks the required ones.
4. The command's own function, in `tasks/ecs/ecs.go`, puts `--timeout` on the context, creates an
   [`ecs.Client`](/code/tasks/ecs/#type-client) and calls its
   [`Deploy`](/code/tasks/ecs/#func-client-deploy).
5. `Deploy`, in `tasks/ecs/client.go`, runs the `aws` CLI through
   [`execx.Output`](/code/internal/execx/#func-output), which logs each command line to stderr. Plain
   functions decide what the answers mean: [`SetImage`](/code/tasks/ecs/#func-setimage) edits the
   task definition and [`Progress`](/code/tasks/ecs/#func-progress) judges the rollout.
6. The new task definition's ARN goes to stdout. An error goes back up to `cli.Execute`, which
   prints it once and turns it into the exit code.

Most commands have this shape: **a thin command** (flags, help, output) over **a client or plain
functions** that do the work. That split is what makes the work testable, and reusable without the
command line.

## Files at the root

| File | What it is |
| --- | --- |
| `README.md` | The front page on GitHub: what `bh` is, how to install it, how to develop it |
| `CHANGELOG.md` | An entry per release. Written by `bh changelog release`, not by hand |
| `CLAUDE.md` | Instructions for AI coding assistants working in the repository. It points to a private repository of shared rules; everything a contributor needs is in these docs |
| `LICENSE` | MIT |
| `Makefile` | Every development task: see [Tests, scripts and workflows](tests-and-tooling.md#makefile) |
| `go.mod`, `go.sum` | The Go version and the dependencies, each explained under [Dependencies](../development/architecture.md#dependencies) |
| `.gitignore` | Leaves out build output, the coverage profile, Terraform working files, and editor files |

`docs/` holds this site's pages, and `changes/` a
[change file](../development/releasing.md#change-files) for each change that isn't released yet.

## Keeping these pages right

`go test ./cmd/docs` checks them, so CI does too:

- Every file git tracks, apart from `docs/` and `changes/`, must be named on one of these pages by
  its full path. A new file fails the test until it's described, and so does a page that still
  describes a deleted source file.
- Every link into the code reference must reach a declaration that exists, so renaming a function
  fails the test until the page follows.

No test can check that the words are still true. When you change how a file works, reread its
section.
