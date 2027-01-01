<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/readme/lockup-dark.svg">
    <img src="docs/readme/lockup-light.svg" alt="build-helpers (bh)" width="440">
  </picture>
</p>

<p align="center">
  <code>bh</code>, one Go binary of CI/CD helpers: Terraform plan gates, registry logins and image pushes,<br>
  and container releases to Amazon ECS, Azure Container Apps and Kubernetes, from GitLab CI or GitHub Actions.
</p>

<p align="center">
  <a href="CHANGELOG.md"><img alt="Latest release" src="https://img.shields.io/github/v/tag/ccn8-caleb/build-helpers?sort=semver&label=version&color=84cc16"></a>
  <a href="https://github.com/ccn8-caleb/build-helpers/actions/workflows/docs.yml"><img alt="CI" src="https://github.com/ccn8-caleb/build-helpers/actions/workflows/docs.yml/badge.svg?branch=master"></a>
  <a href="#tests-and-coverage"><img alt="Coverage 90%" src="https://img.shields.io/badge/coverage-90%25-22c55e"></a>
  <a href="LICENSE"><img alt="MIT licence" src="https://img.shields.io/badge/licence-MIT-64748b"></a>
</p>

<p align="center">
  <b><a href="https://build-docs.concatn8.com">Read the docs</a></b> ·
  <a href="CHANGELOG.md">Changelog</a> ·
  <a href="https://github.com/ccn8-caleb/build-helpers/issues">Report a problem</a>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/readme/overview-dark.webp">
    <img src="docs/readme/overview-light.webp" alt="The docs site's overview page: the bh command groups, each with what it's for, and the navigation down the left" width="860">
  </picture>
</p>

## At a glance

| | |
| --- | --- |
| **Version** | The newest tag, in the badge above and the [changelog](CHANGELOG.md) (alpha: commands and flags may still change). Docs at [build-docs.concatn8.com](https://build-docs.concatn8.com) |
| **Tests** | 249 tests in 25 packages: **90% of statements**, 96% of functions. Go measures statements, not lines or branches. Every command is tested end to end against fake cloud CLIs, and CI fails if coverage drops below 90%. [Details](#tests-and-coverage) |
| **Real clouds** | `bh release` passes its five scenarios on Amazon ECS, Amazon EKS, Azure Kubernetes Service and Azure Container Apps, in environments the tests create and destroy. [Details](#real-cloud-tests) |
| **Install** | `go install github.com/ccn8-caleb/build-helpers/cmd/bh@latest` |
| **Requires** | Go 1.26 or newer to install. Each group calls its tool's own CLI (`terraform`, `kubectl`, `docker`, `aws`, `az`) when you use it |

## Contents

- [Using build-helpers](#using-build-helpers)
  - [Screenshots](#screenshots) · [Getting started](#getting-started) · [What's in it](#whats-in-it) · [One release, any pipeline](#one-release-any-pipeline) · [Failures that explain themselves](#failures-that-explain-themselves) · [Example: a Terraform plan on a pull request](#example-a-terraform-plan-on-a-pull-request) · [Shell completion](#shell-completion)
- [Developing](#developing)
  - [Running it locally](#running-it-locally) · [Tests and coverage](#tests-and-coverage) · [Real-cloud tests](#real-cloud-tests) · [Code layout](#code-layout) · [Adding a command](#adding-a-command) · [Versions and releases](#versions-and-releases)
- [Credits and licence](#credits-and-licence)

---

## Using build-helpers

Pipelines collect shell snippets that every project copies and nobody tests. `bh` replaces them
with tested commands that give clear output and the same exit codes everywhere: `0` passed, `1`
the task ran and found a problem, `2` bad usage. It runs the same in GitLab CI/CD, GitHub Actions
and on your machine.

The full documentation is at **[build-docs.concatn8.com](https://build-docs.concatn8.com)**: a
first lesson, how each helper works, guides for GitLab and GitHub, a command reference generated from the code, a
[walk through every file](docs/codebase/index.md), and a code reference of every Go package. The same pages are readable as Markdown in [`docs/`](docs/index.md).

### Screenshots

| How a helper works | Command reference, dark theme |
| :---: | :---: |
| <img src="docs/readme/release-helpers.webp" alt="The Release helpers page: the three release steps and the table of deploy targets" width="420"> | <img src="docs/readme/reference-dark.webp" alt="The generated reference page for bh kubernetes deploy in the dark theme, with usage and examples" width="420"> |

| The GitLab guide on a phone | Command reference on a phone, dark theme |
| :---: | :---: |
| <img src="docs/readme/phone-gitlab-guide.webp" alt="The Using bh in GitLab CI/CD guide on a phone" width="220"> | <img src="docs/readme/phone-reference-dark.webp" alt="The bh kubernetes deploy reference page on a phone in the dark theme" width="220"> |

### Getting started

New to `bh`? The [Get started lesson](docs/get-started.md) takes about ten minutes, from installing it to
a first check in a pipeline, and needs only Go. In short:

1. **Install it** (Go 1.26 or newer). `go install` puts `bh` in `$(go env GOPATH)/bin`, usually
   `~/go/bin`, so make sure that's on your `PATH`:

   ```sh
   go install github.com/ccn8-caleb/build-helpers/cmd/bh@latest     # newest release
   go install github.com/ccn8-caleb/build-helpers/cmd/bh@v<x.y.z>   # pin a release in pipelines
   bh --version
   ```

2. **Find your way around:** `bh --help` lists the groups, `bh terraform --help` a group's
   commands, and `bh tf plan-summary --help` a command's flags and examples. Typos get "did you mean"
   suggestions.
3. **Turn on completion** for your shell (see [Shell completion](#shell-completion)).
4. **Put it in a pipeline** with the [GitLab CI/CD guide](docs/guides/gitlab-ci.md) or the
   [GitHub Actions guide](docs/guides/github-actions.md). Pin a release while `bh` is in alpha, so a
   new one can't change a pipeline under you.

### What's in it

`bh <group> <command> [flags] [args]`, with the groups named after the tool they work with:

| Group | What it's for |
| --- | --- |
| [`bh run`](docs/helpers/run.md) | Any command unchanged (`bh run -- terraform test`), with a status line, a JSON record of each run, the same command across many directories, and secrets from OpenBao, AWS, Azure and others (`--vals`) |
| [`bh report`](docs/helpers/report.md) | A job's report as a table of steps, outcomes and durations, as text or markdown for the job summary |
| [`bh terraform`](docs/helpers/terraform.md) (`tf`) | Formatting and validation checks and every directory's tests across a repository, test coverage (tested directories and validation rules), plan summaries for pull requests, a "no destroys" gate |
| [`bh github`](docs/helpers/github.md) (`gh`) | Step outputs, env vars, job summaries, and pull request comments that update in place |
| [`bh kubernetes`](docs/helpers/kubernetes.md) (`k8s`) | Deploys that fail fast on stuck pods, scaling, parallel rollout waits, Jobs run to completion with their logs, AKS and EKS credentials, flagging `:latest` and unpinned images, schema validation of manifests and Kustomize output |
| [`bh docker`](docs/helpers/docker.md) | Registry login on AWS, Azure, Google Cloud or anywhere else; tags every job in a pipeline agrees on; pushes |
| [`bh ecs`](docs/helpers/ecs.md) / [`bh aca`](docs/helpers/aca.md) | Deploy an image to an ECS service or a Container App, wait for it, and show why it failed |
| [`bh release`](docs/helpers/release.md) | A whole container release (push, deploy, clean up), configured once through pipeline variables |
| [`bh static`](docs/helpers/static.md) (`web`) | Versioned asset URLs and a service worker precache for static PWAs; a changelog check |
| [`bh changelog`](docs/helpers/changelog.md) | Change files per pull request, turned into the version and `CHANGELOG.md` entry at release; release tags and the version gate |
| [`bh align`](docs/helpers/align.md) | Which repositories have drifted from a policy you keep as data: settings, rulesets, files, workflow permissions and pinned versions; a starter policy for your own |

Every command is listed with its flags in the
[command reference](https://build-docs.concatn8.com/reference/bh/).

### One release, any pipeline

`bh release push`, `deploy` and `cleanup` ship a container image in three steps. Pipeline
variables are the interface: set the registry, the image and the service, and `bh` works out the
cloud and the target from them. It reads the branch, commit and pipeline number from GitLab CI or
GitHub Actions alike, so the deploy job computes the same image tag the build job pushed, with
nothing passed between jobs.

A **canary** mode deploys to a pre-environment, scales it back down if the release fails, and
`cleanup` scales it to zero when you're done. Targets are Amazon ECS, Azure Container Apps, and
Kubernetes on AKS, EKS or any kubeconfig context. Details: [Release helpers](docs/helpers/release.md).

### Failures that explain themselves

A failed deploy says why, instead of timing out:

- **ECS:** `bh ecs deploy` prints why the new tasks stopped (an exit code, a missing image).
- **Container Apps:** `bh aca` fails as soon as a replica can't pull its image or keeps crashing,
  rather than when Azure gives up 10 minutes later, and prints the revision's system logs
  (`ImagePullFail`, `ContainerTerminated … exit code '3'`).
- **Kubernetes:** `bh kubernetes deploy` fails at once when a pod can't pull its image or keeps
  crashing, with the container's last log lines.

### Example: a Terraform plan on a pull request

```yaml
- run: terraform plan -out tfplan
  working-directory: infra
- run: bh tf plan-summary --plan tfplan --dir infra --format markdown > plan.md
- run: bh gh summary plan.md
- run: bh gh comment --marker tf-plan --body-file plan.md
  env:
    GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}
- run: bh tf plan-summary --plan tfplan --dir infra --deny-destroy
```

The summary goes into the job summary and one pull request comment that's updated on every push,
and the last step fails the job if the plan destroys anything. Outside GitHub Actions, the
`github output`, `env` and `summary` commands print to stdout instead.

### Shell completion

```sh
source <(bh completion bash)              # bash, current shell
bh completion zsh > "${fpath[1]}/_bh"     # zsh, persistent (then restart the shell)
bh completion fish | source               # fish
```

Completion covers groups, commands and flags, plus flag values, Terraform directories, and live
namespaces, contexts and workloads from `kubectl` (it gives up after 1.5 s if the cluster is
unreachable). `bh completion <shell> --help` shows persistent setup.
More: [Shell completion](docs/guides/shell-completion.md).

---

## Developing

Go 1.26 with [Cobra](https://github.com/spf13/cobra) for the command line. Each group lives in
`tasks/<group>/` and calls external tools (`terraform`, `kubectl`, `aws`, `az`, `docker`) through
one runner, so tests replace them with canned responses. The docs site is a small Go server in
`cmd/docs` that renders `docs/`, the command reference from each command's help text, and the code
reference from the doc comments.
[Architecture](docs/development/architecture.md) has the conventions,
[Inside the code](docs/codebase/index.md) explains every file, and
[Extending and reusing the code](docs/development/reusing-the-code.md) says what you can import into
your own Go program.

### Running it locally

```sh
make check          # go vet + the tests with the coverage floor, as CI runs them
make build          # bin/bh; bh --version shows the version and commit
make install        # go install from this checkout
make docs           # docs site on http://localhost:6060, rebuilt on code changes
make docs-export    # the static site in _site/, as deployed
make e2e-local      # the release scenarios on a throwaway local cluster (kind), about 6 minutes
make testenv-check  # terraform fmt/validate of infra-nexus's test environments and a compile check of the e2e tests
```

### Tests and coverage

```sh
go test ./...        # every test
tools/coverage.sh    # what CI runs: the tests with coverage; fails below tools/coverage-floor
```

Commands are tested the way a pipeline runs them: through the real command tree, with flags,
environment variables and exit codes, against fake `aws`, `az`, `kubectl`, `docker`, `git` and
`terraform` programs that return recorded responses and log every call
([`internal/clitest`](https://build-docs.concatn8.com/code/internal/clitest/)). The fakes are the
only programs on `PATH`, so a test can never reach a real cloud. `go test ./cmd/docs` also checks
every link and anchor in the docs, that every declaration has a doc comment, and that
every file is described.
Coverage on 2027-01-01, in statements:

| Package | Statements |
| --- | ---: |
| `internal/app`, `internal/workload` | 100% |
| `internal/steps` | 99% |
| `internal/runner`, `tasks/report` | 98% |
| `tasks/aca`, `tasks/release` | 97% |
| `internal/cli`, `tasks/terraform` | 96% |
| `internal/ci`, `internal/execx`, `internal/version`, `tasks/align`, `tasks/run` | 95% |
| `internal/tools`, `tasks/docker` | 94% |
| `tasks/changelog`, `tasks/kubernetes` | 93% |
| `tasks/github` | 91% |
| `tasks/ecs` | 90% |
| `tasks/static` | 89% |
| `internal/report` | 87% |
| `internal/clitest` | 83% |
| `cmd/docs` | 79% |
| `testenv/cmd/baoenv` | 56% |
| **All** | **90%** |

Left without unit tests, on purpose: `cmd/bh` (only `main`), the docs server's watch-and-rebuild
loop, and `baoenv`'s calls to OpenBao and `az login`. Most of what's left uncovered in the `tasks/`
packages is error handling for failures the fakes don't produce, such as a temporary directory
that can't be created. For `bh release`, the [real-cloud tests](#real-cloud-tests) also run the
whole path against real services. Add tests with every change: CI fails if total coverage drops
below the floor in `tools/coverage-floor`.

### Real-cloud tests

`testenv/` holds end-to-end tests for every `bh release` target. The Terraform for the small,
short-lived AWS and Azure environments they run in is in
[infra-nexus](https://github.com/ccn8-caleb/infra-nexus), fetched at a pinned commit. The tests run five release scenarios against them: a good
canary, a good stable deploy, a missing image, a crashing container, and the cleanup. They fail if
`bh` only timed out or couldn't say why. Container Apps get more checks (rejected images, pinned traffic,
scaling), and both clusters get a GitOps check. `make e2e-local` runs the same scenarios on a local cluster
for free.

```sh
TF_VAR_enable_eks=false make e2e-aws      # create, test, always destroy (billed!)
TF_VAR_enable_aks=false make e2e-azure
```

| Target | Last run | Time |
| --- | --- | --- |
| Amazon ECS | PR #74, 2026-12-31, passed | 55 minutes, with EKS |
| Amazon EKS | PR #74, 2026-12-31, passed | (the same run) |
| Azure Kubernetes Service | after PR #75, 2027-01-01, passed | 52 minutes, with Container Apps |
| Azure Container Apps | after PR #79, 2027-01-01, one check failed on a short Azure outage, which [#80](https://github.com/ccn8-caleb/build-helpers/pull/80) handles | 52 minutes |

These create billed resources, so they run by hand, not in CI. Setup, costs and cleanup:
[Reference environments and real-cloud tests](docs/guides/reference-environments.md).

### Code layout

```
cmd/bh/            entry point for the bh binary
cmd/docs/          documentation server and generators (make docs)
internal/app/      root command: lists the enabled groups
internal/cli/      Cobra helpers: groups, exit codes, completion helpers
internal/execx/    running external tools (terraform, kubectl, ...)
internal/ci/       GitLab CI/CD and GitHub Actions detection (branch, commit, pipeline number)
internal/steps/    a line per directory for multi-directory commands, full output on failure
internal/runner/   running commands as timed, recorded steps
internal/report/   the JSON run reports
internal/tools/    what bh knows about particular tools: safe flags, exit codes, summary lines
internal/clitest/  fake command-line tools, for testing commands
internal/version/  the version, and the build read from Go's build info
internal/workload/ shared by the deploy targets: which container to update, and the wait loop
tasks/<group>/     one package per group: run, report, terraform, github, kubernetes, docker,
                   ecs, aca, release, static, changelog, align
testenv/           the real-cloud e2e tests and their scripts
docs/              the docs site's pages; docs/decisions/ holds the decision records
tools/             CI scripts (the coverage floor)
```

### Adding a command

1. Create `tasks/<name>/` with a `Command() *cobra.Command` built by
   `cli.Group("name", "summary", aliases, subcommands...)`, and add it to `NewRoot` in
   `internal/app/app.go`.
2. Validate arguments with `cli.Args(...)` so bad usage exits 2. Return `cli.Usagef(...)` for bad
   input and `cli.Failf(...)` when a check finds problems.
3. Write through `cmd.OutOrStdout()` and `cmd.ErrOrStderr()`, and call external tools through
   `execx`, so the command can be tested.
4. Add completion for new arguments and flags.
5. Document it in `docs/helpers/<name>.md` in the same change, and describe its files under
   `docs/codebase/`.

Details: [Adding commands](docs/development/adding-commands.md).

### Versions and releases

- **Branches:** work happens on feature branches merged into **`development`**, which collects the
  next release. Pushes and pull requests run gofmt, vet, the tests and `make testenv-check`, but never release. A release
  is a pull request from `development` into **`master`**.
- **Version:** semver in `internal/version/version.go`, a patch bump for every release (0.1.7,
  0.1.8, …), with a `## [x.y.z]` entry in [CHANGELOG.md](CHANGELOG.md). Neither is written by hand:
  every pull request adds a **change file** to [`changes/`](changes/README.md), and opening the
  release pull request turns them into the version and its changelog entry (`bh changelog`).
- **Every push to `master` is a release:** CI checks that the version isn't released yet, tags it
  `v<version>` and deploys the docs, so `go install …@latest` is always `master`. Tags are never
  made by hand.
- **Decisions** that are hard to reverse get a record in [`docs/decisions/`](docs/decisions/).

Details: [Releasing](docs/development/releasing.md).

---

## Credits and licence

build-helpers is [MIT licensed](LICENSE). It's one of the [concatn8](https://concatn8.com)
projects: Kanji Nexus and the other concatn8 apps deploy with `bh static`.

- **Libraries:** [Cobra](https://github.com/spf13/cobra) (Apache 2.0) and
  [pflag](https://github.com/spf13/pflag) (BSD 3-Clause) for the command line;
  [HCL](https://github.com/hashicorp/hcl) (MPL 2.0) reads Terraform files for `bh tf coverage`,
  with its dependencies [go-cty](https://github.com/zclconf/go-cty) (MIT),
  [levenshtein](https://github.com/agext/levenshtein) (Apache 2.0),
  [go-textseg](https://github.com/apparentlymart/go-textseg) (MIT),
  [go-wordwrap](https://github.com/mitchellh/go-wordwrap) (MIT) and
  [x/text](https://pkg.go.dev/golang.org/x/text) (BSD 3-Clause);
  [goldmark](https://github.com/yuin/goldmark) (MIT) renders the docs site;
  [mousetrap](https://github.com/inconshreveable/mousetrap) (Apache 2.0), through Cobra, on Windows.
- **Font:** the docs site uses a Latin subset of [Inter](https://rsms.me/inter/) (SIL Open Font
  License, `cmd/docs/assets/inter-LICENSE.txt`). The lockup's text is [DejaVu Sans Mono](https://dejavu-fonts.github.io/)
  Bold (DejaVu fonts licence, based on the Bitstream Vera licence), converted to outlines.
