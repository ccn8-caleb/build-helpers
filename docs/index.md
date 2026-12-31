# build-helpers

> These docs are published at [build-docs.concatn8.com](https://build-docs.concatn8.com) from the
> `docs/` folder and the code of [ccn8-caleb/build-helpers](https://github.com/ccn8-caleb/build-helpers).

`bh` is a single Go binary of CI/CD helper tasks, grouped by the tool they work with. It's in
**alpha** (0.x): commands and flags may still change between releases. See the
[changelog](/changelog/).

```text
bh <group> <command> [flags] [args]
```

| Group | Alias | What it's for |
| --- | --- | --- |
| [`bh run`](/reference/bh/run/) | | Any command, unchanged: timed, recorded in a JSON report, and run across many directories |
| [`bh report`](/reference/bh/report/) | | A report's commands as a table of steps, outcomes and durations, in text or markdown |
| [`bh github`](/reference/bh/github/) | `gh` | Step outputs, env vars, job summaries and update-in-place PR comments in GitHub Actions |
| [`bh terraform`](/reference/bh/terraform/) | `tf` | Formatting and validation checks, every directory's tests, plan summaries and a "no destroys" gate |
| [`bh kubernetes`](/reference/bh/kubernetes/) | `k8s` | Deploying images and waiting for them, scaling, AKS and EKS credentials, rollout gating, Jobs, image linting and manifest validation |
| [`bh docker`](/reference/bh/docker/) | | Registry login on AWS, Azure, GCP or anywhere, generated image tags, and pushes |
| [`bh ecs`](/reference/bh/ecs/) | | Deploy an image to an ECS service and wait for it, with the reasons when it fails; scale services |
| [`bh aca`](/reference/bh/aca/) | | Deploy an image to an Azure Container App and wait for its revision, with system logs when it fails |
| [`bh release`](/reference/bh/release/) | | Push, deploy and clean up a container release, configured once through pipeline variables |
| [`bh static`](/reference/bh/static/) | `web` | Stamping a static PWA for deployment and checking its version has a changelog entry |
| [`bh changelog`](/reference/bh/changelog/) | | Change files per pull request, turned into the next version and its changelog entry at release |
| [`bh align`](/reference/bh/align/) | | Checking that repositories follow a shared policy: settings, rulesets, files and workflows |

Each helper wraps a chore that pipelines usually do with fragile shell snippets, and gives it clear
output, consistent [exit codes](#exit-codes) and `--help` text.

## Install

From a checkout of this repository:

```sh
make install          # installs bh into $(go env GOPATH)/bin, usually ~/go/bin
bh --version
```

Or build a binary in place with `make build` (writes `bin/bh`). Anywhere with Go installed,
including pipelines:

```sh
go install github.com/ccn8-caleb/build-helpers/cmd/bh@latest    # newest release
go install github.com/ccn8-caleb/build-helpers/cmd/bh@v0.1.0    # a specific release
go install github.com/ccn8-caleb/build-helpers/cmd/bh@development  # unreleased work on development
```

See [Using bh in GitHub Actions](guides/github-actions.md). The source is at
[github.com/ccn8-caleb/build-helpers](https://github.com/ccn8-caleb/build-helpers).

## Quick start

```sh
bh --help                                   # list groups
bh terraform --help                         # list a group's commands
bh tf plan-summary --help                   # flags and examples for one command

bh tf fmt-check infra/                      # fail if any .tf file needs formatting
bh tf plan-summary -p tfplan -C infra -o markdown
bh k8s image-lint k8s/                      # flag :latest and untagged images
bh k8s rollout-wait -n prod deploy/api deploy/worker
bh docker tag-name                          # e.g. main__1a2b3c4d
bh docker push -s myapp-api -r ghcr.io/acme -t auto -t stable --login
bh ecs deploy -c prod -s api -i 123456789012.dkr.ecr.us-east-1.amazonaws.com/api:v2
bh release push && bh release deploy        # everything from pipeline variables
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
| `2` | Invalid usage: unknown command or flag, missing or bad arguments | `bh tf plan-summary` without `--plan` or `--json` |

Error messages go to stderr, prefixed with the command that failed (`bh terraform fmt-check: ...`).
Results meant to be piped (summaries, findings, comment URLs) go to stdout.

## Running outside CI

Every command works on your machine too, and in GitLab CI/CD as well as GitHub Actions.
Commands that need pipeline details, like `bh docker tag-name`, read them from either platform's
variables, or from your git checkout locally. The `bh github output`, `env` and `summary` commands
write to files that only exist inside GitHub Actions; outside Actions they print what they would
have written, so you can preview them.

## Where to next

- **How the helpers work:** what each command does under the hood, with its rules and edge cases:
  [Running any command](helpers/run.md), [Reports](helpers/report.md), [GitHub](helpers/github.md), [Terraform](helpers/terraform.md), [Kubernetes](helpers/kubernetes.md),
  [Static sites](helpers/static.md), [Docker](helpers/docker.md), [ECS](helpers/ecs.md),
  [Container Apps](helpers/aca.md), [Release](helpers/release.md), [Changelog](helpers/changelog.md),
  [Align](helpers/align.md).
- **Guides:** [GitHub Actions workflows](guides/github-actions.md), [GitLab CI/CD pipelines](guides/gitlab-ci.md),
  [reference environments and real-cloud tests](guides/reference-environments.md) and
  [shell completion](guides/shell-completion.md).
- **Command reference:** every command and flag, generated from the code. Start at [`bh`](/reference/bh/).
- **Inside the code:** what every file does and how the parts work together, page by page. Start at
  [The codebase, file by file](codebase/index.md).
- **Code reference:** every Go package, type and function, generated from the source and its doc
  comments, for extending `bh`. Start at [Packages](/code/).
- **Development:** [architecture](development/architecture.md), [adding commands](development/adding-commands.md),
  [extending and reusing the code](development/reusing-the-code.md),
  [the code reference](development/code-reference.md) and [this docs site](development/docs-site.md).
