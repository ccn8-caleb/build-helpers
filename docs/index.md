# build-helpers

> These docs are published at [build-docs.concatn8.com](https://build-docs.concatn8.com) from the
> `docs/` folder and the code of [ccn8-caleb/build-helpers](https://github.com/ccn8-caleb/build-helpers).

`ci` is a single Go binary of CI/CD helper tasks, grouped by the tool they work with:

```text
ci <group> <command> [flags] [args]
```

| Group | Alias | What it's for |
| --- | --- | --- |
| [`ci github`](/reference/ci/github/) | `gh` | Step outputs, env vars, job summaries and update-in-place PR comments in GitHub Actions |
| [`ci terraform`](/reference/ci/terraform/) | `tf` | Formatting and validation checks, plan summaries and a "no destroys" gate |
| [`ci kubernetes`](/reference/ci/kubernetes/) | `k8s` | Waiting on rollouts and linting container image references in manifests |

Each helper wraps a chore that pipelines usually do with fragile shell snippets, and gives it clear
output, consistent [exit codes](#exit-codes) and `--help` text.

## Install

From a checkout of this repository:

```sh
make install          # installs ci into $(go env GOPATH)/bin, usually ~/go/bin
ci --version
```

Or build a binary in place with `make build` (writes `bin/ci`). Anywhere with Go installed,
including pipelines:

```sh
go install github.com/ccn8-caleb/build-helpers/cmd/ci@latest
```

See [Using ci in GitHub Actions](guides/github-actions.md). The source is at
[github.com/ccn8-caleb/build-helpers](https://github.com/ccn8-caleb/build-helpers).

## Quick start

```sh
ci --help                                   # list groups
ci terraform --help                         # list a group's commands
ci tf plan-summary --help                   # flags and examples for one command

ci tf fmt-check infra/                      # fail if any .tf file needs formatting
ci tf plan-summary -p tfplan -C infra -o markdown
ci k8s image-lint k8s/                      # flag :latest and untagged images
ci k8s rollout-wait -n prod deploy/api deploy/worker
```

Set up [shell completion](guides/shell-completion.md) to tab-complete commands, flags, and even
live Kubernetes namespaces and workloads.

## Exit codes

Every command uses the same exit codes, so pipelines can tell "the check found something" from
"the command was called wrong":

| Code | Meaning | Example |
| --- | --- | --- |
| `0` | Success | The plan has no destroys |
| `1` | The task ran and failed or found problems, or an unexpected error happened | `fmt-check` found unformatted files; `kubectl` is missing |
| `2` | Invalid usage: unknown command or flag, missing or bad arguments | `ci tf plan-summary` without `--plan` or `--json` |

Error messages go to stderr, prefixed with the command that failed (`ci terraform fmt-check: ...`).
Results meant to be piped (summaries, findings, comment URLs) go to stdout.

## Running outside CI

Every command works on your machine too. The `ci github output`, `env` and `summary` commands
write to files that only exist inside GitHub Actions; outside Actions they print what they would
have written, so you can preview them.

## Where to next

- **How the helpers work:** what each command does under the hood, with its rules and edge cases:
  [GitHub](helpers/github.md), [Terraform](helpers/terraform.md), [Kubernetes](helpers/kubernetes.md).
- **Guides:** [GitHub Actions workflows](guides/github-actions.md) and [shell completion](guides/shell-completion.md).
- **Command reference:** every command and flag, generated from the code. Start at [`ci`](/reference/ci/).
- **Development:** [architecture](development/architecture.md), [adding commands](development/adding-commands.md)
  and [this docs site](development/docs-site.md).
