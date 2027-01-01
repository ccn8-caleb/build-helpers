# build-helpers

`bh` is one program that does the chores of a CI/CD pipeline: checking files, building image tags,
deploying a container and waiting until it runs. It replaces the shell snippets that every project
copies and nobody tests, and it works the same in GitHub Actions, in GitLab CI/CD and on your machine.

When something is wrong, it says what and where:

```text
$ bh k8s image-lint k8s/
k8s/web.yaml:14: nginx:latest: uses :latest
bh kubernetes image-lint: 1 image problem(s) in 1 file(s) scanned
```

**New here? [Get started](get-started.md)** takes about ten minutes and needs only Go: no cloud
account and no cluster.

## What do you want to do?

**Use `bh` in a pipeline**

| I want to | Go to |
| --- | --- |
| Try `bh` and put a first check in a pipeline | [Get started](get-started.md) |
| Review Terraform plans on pull requests, and block destroys | [Terraform plan on pull requests](guides/github-actions.md#terraform-plan-on-pull-requests) |
| Build an image and push it to a registry | [Build and push an image](guides/github-actions.md#build-and-push-an-image) |
| Deploy a container to Amazon ECS | [On GitHub](guides/github-actions.md#ship-to-amazon-ecs) or [on GitLab](guides/gitlab-ci.md#a-release-pipeline) |
| Deploy a container to Azure Container Apps | [Deploying to Azure Container Apps](guides/gitlab-ci.md#deploying-to-azure-container-apps) |
| Deploy a container to Kubernetes | [Deploying to Kubernetes](guides/gitlab-ci.md#deploying-to-kubernetes-aks-eks) |
| Catch unpinned images and invalid manifests | [Lint images](helpers/kubernetes.md#lint-image-references) and [validate manifests](helpers/kubernetes.md#validate-manifests) |
| Give a pipeline step a secret from OpenBao, AWS or Azure, without showing it | [Give a pipeline step its secrets](guides/secrets.md) |
| See which step of a job failed, and which is slow | [Reports](helpers/report.md#in-a-pipeline) |

**Look something up**

| I want to | Go to |
| --- | --- |
| Find the command for a job | [What bh does](#what-bh-does), below |
| See a command's flags | [Command reference](/reference/bh/), or `--help` in the terminal |
| Know why a command failed the job | [Exit codes](#exit-codes), below |
| See what changed in a release | [Changelog](/changelog/) |

**Change `bh`, or reuse its code**

| I want to | Go to |
| --- | --- |
| Add a command | [Adding commands](development/adding-commands.md) |
| Understand how it's built | [Architecture](development/architecture.md), then [the codebase, file by file](codebase/index.md) |
| Use parts of it in my own Go program | [Extending and reusing the code](development/reusing-the-code.md) |

## Install

With [Go](https://go.dev/dl/) 1.26 or newer, on your machine or in a pipeline:

```sh
go install github.com/ccn8-caleb/build-helpers/cmd/bh@latest       # the newest release
go install github.com/ccn8-caleb/build-helpers/cmd/bh@v0.2.0       # a specific release
go install github.com/ccn8-caleb/build-helpers/cmd/bh@development  # unreleased work
```

`bh` goes into `$(go env GOPATH)/bin`, usually `~/go/bin`, which has to be on your `PATH`. From a
checkout of the repository, `make install` does the same, and `make build` writes `bin/bh`.

`bh` is in **alpha** (0.x): commands and flags may still change between releases, so pin a version in
pipelines.

## What bh does

Commands are grouped by the tool they work with: `bh <group> <command> [flags] [args]`. Each page
explains its commands' rules, output and edge cases.

| Group | Alias | What it's for |
| --- | --- | --- |
| [`bh run`](helpers/run.md) | | Any command, unchanged: timed, recorded in a JSON report, run across many directories, and given secrets from a store |
| [`bh report`](helpers/report.md) | | A report's commands as a table of steps, outcomes and durations, in text or markdown |
| [`bh github`](helpers/github.md) | `gh` | Step outputs, env vars, job summaries and update-in-place PR comments in GitHub Actions |
| [`bh terraform`](helpers/terraform.md) | `tf` | Formatting and validation checks, every directory's tests, plan summaries and a "no destroys" gate |
| [`bh kubernetes`](helpers/kubernetes.md) | `k8s` | Deploying images and waiting for them, scaling, AKS and EKS credentials, rollout gating, Jobs, image linting and manifest validation |
| [`bh docker`](helpers/docker.md) | | Registry login on AWS, Azure, GCP or anywhere, generated image tags, and pushes |
| [`bh ecs`](helpers/ecs.md) | | Deploy an image to an ECS service and wait for it, with the reasons when it fails; scale services |
| [`bh aca`](helpers/aca.md) | | Deploy an image to an Azure Container App and wait for its revision, with system logs when it fails |
| [`bh release`](helpers/release.md) | | Push, deploy and clean up a container release, configured once through pipeline variables |
| [`bh static`](helpers/static.md) | `web` | Stamping a static PWA for deployment and checking its version has a changelog entry |
| [`bh changelog`](helpers/changelog.md) | | Change files per pull request, turned into the next version and its changelog entry at release |
| [`bh align`](helpers/align.md) | | Checking that repositories follow a shared policy: settings, rulesets, files and workflows |

## Exit codes

Every command uses the same exit codes, so pipelines can tell "the check found something" from
"the command was called wrong":

| Code | Meaning | Example |
| --- | --- | --- |
| `0` | Success | The plan has no destroys |
| `1` | The task ran and failed or found problems, or an unexpected error happened | `fmt-check` found unformatted files; `kubectl` is missing |
| `2` | Invalid usage: unknown command or flag, missing or bad arguments | `bh tf plan-summary` without `--plan` or `--json` |

`bh run` is the one exception: it passes on the exit code of the command it ran.

Error messages go to stderr, prefixed with the command that failed (`bh terraform fmt-check: ...`).
Results meant to be piped (summaries, findings, comment URLs) go to stdout.

## Running outside CI

Every command works on your machine too. Commands that need pipeline details, like
`bh docker tag-name`, read them from GitHub's or GitLab's variables, or from your git checkout
locally. The `bh github output`, `env` and `summary` commands write to files that only exist inside
GitHub Actions; outside Actions they print what they would have written, so you can preview them.

> These docs are published at [build-docs.concatn8.com](https://build-docs.concatn8.com) from the
> `docs/` folder and the code of [ccn8-caleb/build-helpers](https://github.com/ccn8-caleb/build-helpers).
