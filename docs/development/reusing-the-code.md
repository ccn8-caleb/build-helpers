# Extending and reusing the code

What you can build on, how to do it, and where the limits are.

## Choose a way in

| You want to | Do this |
| --- | --- |
| Use a helper in a pipeline | [Install `bh`](../index.md#install) and call it. Nothing to write |
| Add a check or a tool to `bh` | [Add a command or a group](adding-commands.md) |
| Use some of the logic in your own Go program | [Import a package from `tasks/`](#import-a-package) |
| Put a `bh` group in your own command-line tool | [Mount the group](#mount-a-group-in-your-own-tool) |
| Use the shared code in `internal/` | [Copy it, or fork](#use-the-internal-packages) |

The licence is [MIT](https://github.com/ccn8-caleb/build-helpers/blob/master/LICENSE): all of these
are allowed, as long as copies of the code keep the licence text.

`bh` is alpha, and that goes for its Go API too: names and signatures can change in any release. Pin a
version in your `go.mod`.

## Import a package

Everything exported under `tasks/` can be imported. Much of it runs nothing, so it needs no cloud, CLI
or command line:

| Need | Use |
| --- | --- |
| Which cloud a registry is on, and how to log in to it | [`docker.ParseRegistry`](/code/tasks/docker/#func-parseregistry), [`docker.PlanLogin`](/code/tasks/docker/#func-planlogin) |
| Repeatable image tags | [`docker.TagName`](/code/tasks/docker/#func-tagname) |
| Counts and addresses from a Terraform plan | [`terraform.Summarize`](/code/tasks/terraform/#func-summarize) |
| Which Terraform validation rules have tests | [`terraform.MeasureCoverage`](/code/tasks/terraform/#func-measurecoverage) |
| Finding `:latest` and unpinned images | [`kubernetes.LintImages`](/code/tasks/kubernetes/#func-lintimages), [`kubernetes.CheckImage`](/code/tasks/kubernetes/#func-checkimage) |
| Strict JSON schemas from CRDs | [`kubernetes.CRDSchemas`](/code/tasks/kubernetes/#func-crdschemas) |
| Reading and writing changelog entries | [`changelog.ParseFragment`](/code/tasks/changelog/#func-parsefragment), [`changelog.Insert`](/code/tasks/changelog/#func-insert) |
| Pull request comments that update in place | [`github.Client`](/code/tasks/github/#type-client) |
| Checking repositories against a policy | [`align.LoadPolicy`](/code/tasks/align/#func-loadpolicy), [`align.Run`](/code/tasks/align/#func-run) |

```go
package main

import (
	"fmt"
	"log"
	"os"

	"github.com/ccn8-caleb/build-helpers/tasks/terraform"
)

func main() {
	// terraform show -json tfplan | go run .
	plan, err := terraform.Summarize(os.Stdin)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("resources destroyed or replaced:", plan.Destroys())
}
```

The deploy clients work the same way. [`ecs.Client`](/code/tasks/ecs/#type-client),
[`aca.Client`](/code/tasks/aca/#type-client) and
[`kubernetes.Client`](/code/tasks/kubernetes/#type-client) run the platform's CLI through a `Run`
field. Replace it to use another way in, such as a proxy, a recording, or a fake in your tests:

```go
c := ecs.NewClient("eu-west-1", os.Stderr)
c.Run = func(ctx context.Context, args ...string) ([]byte, error) {
	args = append([]string{"exec", "prod", "--", "aws"}, args...)
	return exec.CommandContext(ctx, "aws-vault", args...).Output()
}
_, err := c.Deploy(ctx, "prod", "api", "", image, true)
```

## Mount a group in your own tool

Each group's `Command()` returns an ordinary [Cobra](https://github.com/spf13/cobra) command, so
it can go in another program's tree. Environment variables, required flags, help and completion all
work:

```go
root := &cobra.Command{Use: "mytool", SilenceErrors: true, SilenceUsage: true}
root.AddCommand(docker.Command(), kubernetes.Command())
```

**What you lose is the exit codes.** They come from `cli.Execute`, and the error types behind them are
in `internal/cli`, which other modules can't import. Your `main` gets an error with the right message,
but can't tell bad usage (`2`) from a failed check (`1`).

## Use the internal packages

Go doesn't let another module import anything under `internal/`. That covers `cli`, `execx`, `ci`,
`steps`, `tools`, `runner`, `report`, `secrets`, `workload` and `clitest`. It's deliberate, for now: what can be imported
has to be kept stable, and these packages still change as `bh` grows.

Until that changes, you can:

- **Copy a package.** `ci`, `cli`, `execx`, `tools`, `workload` and `version` import nothing else from
  this repository, so each can be copied by itself. `clitest` needs `cli` and `execx`, `steps` needs `ci`
  and `execx`, `report` needs `ci` and `tools`, `secrets` needs `execx`, and `runner` needs `ci`, `execx`, `report`, `steps`,
  `tools` and `version`.
- **Fork the repository** and add your groups to it, in `tasks/` and `internal/app/app.go`. Code in the
  fork can use `internal/`, and new files of your own rarely conflict with updates.

## Where to extend

Each kind of change has one place to start:

| To add | Change |
| --- | --- |
| A command | Its group's package: [Adding commands](adding-commands.md) |
| A group | A new `tasks/<name>/`, and one line in `internal/app/app.go` |
| A deploy target | A new package, and a file in `tasks/release/`: [the steps](../codebase/deploy-targets.md#adding-a-target) |
| A cloud's container registry | `tasks/docker/registry.go` |
| A managed Kubernetes service | `CredentialsCommand` in `tasks/kubernetes/credentials.go`, and the provider lists in `deploycmd.go` and `tasks/release/release.go` |
| A CI system | `Detect` in `internal/ci/ci.go` |
| A tool `bh run` understands | An entry in `table`, in `internal/tools/tools.go`: [the fields](../codebase/steps-and-reports.md#internaltools) |
| A kind of repository check | `tasks/align/checks.go`: [the steps](../codebase/align.md#kinds-of-check) |
| A kind of version file | `versionPatterns` in `tasks/changelog/changelog.go` |
| A step's output format | A mode in `internal/steps/steps.go` |

## Keeping it reusable

What makes the pieces above usable on their own, and worth keeping when you add to them:

- **Decide in plain functions.** Put the logic in a function that takes values and returns values, and
  let the command do the flags and printing.
- **Take what you need as an argument:** a writer, a `Run` function, a way to read variables.
- **Import `internal/`, not another group.** If two groups need the same rule, move it to `internal/`,
  as `internal/workload` was.
- **Export what's useful on its own,** with a comment that makes sense to someone who hasn't seen the
  command.
