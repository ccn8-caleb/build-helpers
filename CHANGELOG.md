# Changelog

Versions follow [semver](https://semver.org/). The version lives in
`internal/version/version.go`. Every release needs an entry here; a test checks it, so CI fails
without one. `bh --version` and the docs site also show the build (commit hash).

**Numbering:** every release bumps the patch number (0.1.1, 0.1.2, …). The minor number only
moves for a milestone called out on purpose. The 0.x series is **alpha**: commands, flags and
output may still change between releases.

## [0.3.2] — 2027-01-01 — A guide to giving a pipeline step its secrets

A new guide shows how to give a pipeline step its secrets: which store to choose, how to put a secret in it, and how GitHub and GitLab jobs read it without a stored password. It covers OpenBao, AWS Parameter Store, AWS Secrets Manager and Azure Key Vault. `bh` itself hasn't changed.

### Added

- **A guide to giving a pipeline step its secrets.** It compares OpenBao, AWS Parameter Store, AWS Secrets Manager and Azure
  Key Vault, and has the commands and jobs to use each from GitHub and GitLab without a stored password. It also says how
  running apps should get theirs. See [Give a pipeline step its
  secrets](https://build-docs.concatn8.com/guides/secrets/).

## [0.3.1] — 2027-01-01 — Secrets for `bh run`, and cancelled jobs that stop safely

`bh run` can now give a command its secrets, straight from OpenBao or a cloud secret store, without ever showing them. It also stops commands safely: a cancelled job gives `terraform apply` time to save its state and release its lock. It no longer drops lines from a command's output, and when a job dies, the log and the report say more about what happened. **Two things change in how `bh run` behaves:** a cancelled command now gets time to finish instead of being killed at once, and in CI the output of a long command is shown while it runs.

### Added

- **The log and the report say when a job died under `bh run`.** In CI, a command's output is shown as it comes once
  it has run for 30 seconds or written 1 MB, so what it wrote isn't lost with bh. When a program was killed because
  the job ran out of memory, bh says so. And a report has each command from the moment it starts: one that bh
  didn't see end stays `unfinished`, which `bh report summary` shows in a later step. See [Output](https://build-docs.concatn8.com/helpers/run/#output).
- **bh notices a cancelled GitHub job without `exec`.** GitHub signals only the step's shell. bh now sees that the
  shell is gone, and gives the command time to stop safely. See [On
  GitHub](https://build-docs.concatn8.com/helpers/run/#on-github).
- **`bh run --vals FILE` gives a command its secrets** from OpenBao, AWS Secrets Manager, AWS Parameter
  Store, Azure Key Vault and the other stores that [`vals`](https://github.com/helmfile/vals) reads. `vals`
  has to be installed. The command's output isn't shown, since it could hold a secret in a form nothing can
  recognise; its exit code and duration are. `--messages FILE` lists known messages, such as
  `connection refused`, and bh says which of them a failed command's output had. If a secret can't be
  read, is empty or is clearly too weak (under 12 characters, or mostly common words and runs such as `1234`),
  the command doesn't start; `--allow-weak NAME` makes an exception for one variable. See [Secrets](https://build-docs.concatn8.com/helpers/run/#secrets).

### Fixed

- **Setting up OpenBao for the real-cloud tests.** The guide needed a tool that is no longer in
  Kintsugi's public repository. It now uses OpenBao's own `bao` commands, which work with any OpenBao
  server, and compares OpenBao with your own `aws` and `az` sign-ins. `baoenv`'s error messages no
  longer point to the old tool either.
- **A cancelled GitLab job no longer breaks a `terraform apply`.** GitLab signals every process in the job itself, and
  terraform quits without saving at a second signal. So bh doesn't send one there, and waits for the command to stop.
- **`bh run` no longer loses output.** In CI, when a command wrote a lot to stdout and stderr at the same
  time, lines could be missing from the log, broken or out of order, and the summary on the status line could be
  wrong. With `-v`, a line could end up inside another. And when another program had made the log non-blocking, as
  Node.js does, most of a long output could be missing. This also goes for the `bh terraform` commands that run
  on it: `fmt-check`, `validate-all` and `test-all`.
- **Stopping `bh run` no longer kills the command at once.** Ctrl-C or a cancelled job could leave `terraform apply`
  without its state saved and with its lock held. bh now tells the command to stop and waits for as long as it
  writes output. It ends a command that has been silent for a minute, or for `--grace`. See [Stopping a
  command](https://build-docs.concatn8.com/helpers/run/#stopping-a-command).

## [0.3.0] — 2027-01-01 — `bh align`, a Get started lesson, and deploys that tell the truth

The 0.3.0 milestone: `bh` can now check whole repositories, not just build and deploy from them. `bh align` finds the ones that have drifted from a policy you keep as data. New users get a ten-minute first lesson, and the docs site explains every file of the code. Deploys are also more honest: on Azure Container Apps, `bh` no longer reports success when nobody gets the new version, or when an app scaled to 0 keeps running. **If you use multiple-revision mode there, some deploys and cleanups that used to pass will now fail,** with the commands that fix it.

### Added

- **`bh aca deploy --allow-no-traffic`** deploys to such an app on purpose, to try a revision before you move
  the traffic to it. It prints a warning about what to look out for, which
  `BH_HIDE_NO_TRAFFIC_WARNING=true` hides for good.
- **`bh align check` finds repositories that have drifted from a shared policy.** Describe your
  repositories and what you expect of them in two JSON files (default branch, rulesets, files,
  workflow permissions and pinned versions), and it reports what doesn't match, as text, markdown
  or JSON. It only reads. Exceptions carry a reason, and what it can't check is never reported as
  aligned.
- **`bh align init` writes a starter policy for your own repositories.** It lists every repository
  of a GitHub user or organization, adds three common rules with a README that explains them, and
  JSON Schemas so your editor completes and checks the files. `--blank` writes it without asking
  GitHub.
- **Inside the code.** New pages on the docs site explain every file in the repository, section by
  section, and how the parts work together. A test fails when a file isn't described.
- **Extending and reusing the code.** A page on what another Go program can import from `bh`, how to
  mount a group in your own tool, where to add things, and what the limits are.
- **Code reference: what each file declares.** Each package's page lists its source files with their
  functions, types and variables, and every declaration now has a doc comment, unexported ones too.
- **More real-cloud tests on Azure:** Container Apps with two containers, with autoscaling, going idle and
  waking, and with `bh aca wait` on its own; and a Let's Encrypt staging certificate on AKS.
- **The real-cloud tests check infra-nexus's GitOps layer.** On EKS and AKS, after the release
  scenarios, the test bootstraps Flux at the pinned infra-nexus commit, waits for it to install
  Envoy Gateway, cert-manager, external-secrets and podinfo, then checks from outside the cluster
  that HTTP redirects to HTTPS and that podinfo answers over HTTPS, with the certificate checked
  against the cluster's private CA, with a message read from the cloud's secret store. The
  environments come from infra-nexus as of its external-secrets change (`NEXUS_REF`), which adds
  the secrets, their stores and the identities that read them; re-apply the bootstraps from it.
- **`make e2e-local`** runs the release tests on a throwaway local Kubernetes cluster, for free. It also
  checks `bh release` on deployments with a HorizontalPodAutoscaler.
- **Get started.** A first lesson on the docs site, from installing `bh` to a check in a pipeline, in
  about ten minutes and with only Go. A test runs every command on the page.

### Changed

- **The EKS test node is a `t3.large`,** since the GitOps layer needs more pods than a
  `t3.medium` takes. `make testenv-aws-down` deletes the load balancers Kubernetes created before
  destroying (`testenv/delete-load-balancers.sh`), so none is left behind and the VPC deletes.
- **The real-cloud tests check that pre-environments really scale back.** After a canary, a cleanup and
  both failed canaries, they read the count from the cloud or the cluster. `bh release cleanup` now runs
  while the canary is still up. Before, it ran last, when the pre-environment was already at 0.
- **The EKS tests run with `AWS_REGION` set to another region,** so they fail if `bh release` doesn't take
  the cluster's region from the registry.
- **The docs site's front page** starts from what you want to do, and sends you to the right page.
- **The docs site's sidebar** puts the lesson and the guides first, and folds the long reference
  sections.
- **The real-cloud tests use infra-nexus's platform modules** (`NEXUS_REF`), where Flux reconciles each
  module and app on its own. The GitOps check waits for all of them, whatever they're called. It now
  fails, rather than skips, when the pinned commit has no GitOps configuration for a cluster.
- **Azure's Container Apps start from an image in Microsoft's registry,** so ECR Public's rate limit can't
  stop the environment from being created. The bootstrap identities haven't changed since the last pin.
- **The AKS test node is a `Standard_D4s_v4`.** AKS's own pods leave too little CPU on a `Standard_D2s_v4`
  for the GitOps layer. It needs 4 vCPUs of DSv4 quota.

### Fixed

- **`bh aca deploy` no longer reports success when nobody gets the new version.** If an app in
  multiple-revision mode has its traffic pinned to older revisions, the deploy now fails before changing
  anything and shows the command that sends traffic to the latest revision. `bh release deploy` does the
  same. With traffic split between revisions, it says what share the new one gets.
- **A Container Apps image that Azure rejects no longer blocks the app.** Azure refuses some images while
  it updates an app, such as one in a registry the app can't pull from. It then rejected every later
  update too, so a failed `bh release` canary couldn't be scaled back to 0. `bh aca deploy` and
  `bh release deploy` now put the previous image and minimum replica count back before they report the
  error (#48).
- **Scaling a Container App to 0 no longer reports success while it keeps running.** In multiple-revision
  mode the new count only applies to the latest revision, so others, such as the one the traffic is pinned to,
  kept running and costing money. `bh aca scale --min-replicas 0` and `bh release cleanup` now fail in that
  case, name those revisions and print the commands that stop them.
- **`bh release deploy --mode canary` on ECS.** If scaling the service up fails, it's now scaled back to
  0, as on Container Apps and Kubernetes. Before, only a failed deploy did that.
- **`bh github comment` reference.** The published page showed this repository as the default of
  `--repo`. The default is the repository of the workflow run, from `GITHUB_REPOSITORY`.
- **`bh run` reports page.** The list of terraform flags whose values are recorded lacked `-backend`,
  `-input` and `-lock`.
- **`bh release deploy` and `cleanup` on EKS with images in ECR Public.** They looked for the cluster in
  `us-east-1`, wherever it was, because that's where `bh` logs in to `public.ecr.aws`. Now they use
  `--region` or the `aws` CLI's own region (`AWS_REGION`). If your cluster is in `us-east-1` and
  neither is set, set one.
- **`bh release cleanup` on EKS.** It now looks for the cluster in the ECR registry's region, as `deploy`
  does and the docs say. Before, it used the `aws` CLI's region, so it could fail to find the cluster.
  `--region` still wins.
- **A short outage no longer fails a good deploy.** While waiting for a deploy, a replica count or a
  Kubernetes Job, one status read that failed (Azure answering `503`, for example) ended the command with an
  error. It's now logged and tried again, and only 5 failures in a row end the wait. This applies to
  Container Apps, ECS and Kubernetes.
- **GitHub Actions examples.** In a repository without Go code, they showed a "Restore cache failed"
  warning on every run. They now turn off `setup-go`'s cache.
- **`--timeout` now stops `az`.** In a pipeline, `bh` stopped only the script that `az` is, then waited for
  the program behind it however long that took, so a hanging `az` hung the job. It now stops everything a
  tool started, and the error says that the time ran out.
- **Scaling a Container App while Azure is still updating it.** `bh aca scale`, `bh release cleanup` and a
  failed canary could see the old replica count, report "already 0", and leave the app running at 1 when
  the update finished. They now wait for the update first, as do `bh aca deploy` and `bh aca wait`.

## [0.2.0] — 2026-12-10 — `bh run`, every CI step wrapped, reported and checked

The 0.2.0 milestone: bh is now the wrapper every CI step runs through, not just a set of deploy helpers. `bh run` (decision 004, from 0.1.18) records each step as a report, the terraform shortcuts run on it, `bh report summary` (0.1.19) turns a job's report into a table, and `bh k8s validate --crd` checks custom resources against their CRDs as strictly as built-in kinds.

### Added

- **`bh k8s validate --crd PATH`.** Validates custom resources against the schemas of the
  CustomResourceDefinitions you give it (a file, or a directory of them, such as a Helm chart's
  `crds/`), as strictly as built-in kinds: a misspelt or misplaced field fails instead of being
  skipped for lack of a schema. Repeatable; no network access or schema catalog needed.

## [0.1.19] — 2026-12-10 — `bh report summary`, a job's report as a table

`bh report summary` prints a job's report (from `bh run`, `bh tf fmt-check`, `validate-all` and `test-all`) as a table of steps, outcomes and durations, as text or as markdown for the job summary. Run it last with `if: always()` to see every step that ran.

### Added

- **`bh report summary [FILE]`.** Prints the commands a report records (from `bh run`, `bh tf
  fmt-check`, `validate-all` and `test-all`) as a table of steps, directories, outcomes,
  durations, exit codes and tool summaries, with totals. `--format markdown` gives a heading and
  table for `bh github summary`; FILE defaults to `BH_REPORT`, and a JOB column appears when the
  records come from more than one CI job. Run it last with `if: always()` to summarise every step.

## [0.1.18] — 2026-12-10 — `bh run`, with reports, under the terraform shortcuts

`bh run -- COMMAND` runs any command unchanged and adds a status line with its duration, the same command across many directories, and JSON report records that later steps and jobs can read (decision 004). `bh terraform fmt-check`, `validate-all` and `test-all` now run on it, so they show durations and take `--report` too.

### Added

- **`bh run -- COMMAND`.** Runs any command unchanged (arguments, environment, stdin, exit code)
  and adds a status line with its duration and the tool's summary (terraform test, plan, apply).
  `--each PATTERN` runs it in every matching directory and fails if any failed; `--report FILE`
  (or `BH_REPORT`) adds a JSON record of each run; in CI, terraform and tofu get
  `TF_IN_AUTOMATION=1` and `TF_INPUT=0` (decision 004). `terraform plan -detailed-exitcode`'s
  exit 2 shows as changes, not a failure; a signal is reported as a shell does (exit 143,
  SIGTERM). Records share a `run_id` per run, name the bh build, and keep the values of flags
  known to be safe (`-chdir`, `-filter`, kubectl's `-n`) while leaving out any value that may be
  a secret.

### Changed

- **`bh terraform fmt-check` runs on `bh run`'s runner,** as `validate-all` and `test-all` do. Its
  line has the duration and, on failure, terraform's exit code; `--report FILE` (or `BH_REPORT`)
  records the run. In CI, terraform gets `TF_IN_AUTOMATION=1` and `TF_INPUT=0`.
- **`bh terraform test-all` runs on `bh run`'s runner,** as `validate-all` does. Each directory's
  line has its duration and terraform's full counts, failures included (`FAILED (exit 1) in 2.0s
  (2 passed, 1 failed)`), and `--report FILE` (or `BH_REPORT`) records every `init` and `test`,
  the counts in the `test` record. In CI, terraform gets `TF_IN_AUTOMATION=1` and `TF_INPUT=0`.
  What it runs and how it exits are unchanged.
- **`bh terraform validate-all` runs on `bh run`'s runner.** Each directory's line has its
  duration, and a failure the exit code of the command that failed. `--report FILE` (or
  `BH_REPORT`) records every `init` and `validate` in `bh run`'s report format. In CI, terraform
  gets `TF_IN_AUTOMATION=1` and `TF_INPUT=0`. What it checks and how it exits are unchanged.

### Fixed

- **`bh terraform fmt-check` without terraform** said files needed formatting. It now says
  terraform isn't on the `PATH`.

## [0.1.17] — 2026-12-09 — Container Apps fails a bad image in about a minute

`bh aca` now fails a missing image or a crashing container about a minute after the deploy, from the replicas' state. Before, it waited about 10 minutes for Azure to mark the revision `ActivationFailed`.

### Changed

- **`bh aca` fails a bad image or a crashing container at once.** While waiting, `deploy`, `wait`
  and `scale` (above 0) read the revision's replicas and print each container problem as it
  appears. A replica that can't pull its image or keeps crashing (`ImagePullBackOff`,
  `CrashLoopBackOff` and the other reasons the Kubernetes wait treats as fatal) fails the wait
  then, instead of when Azure marks the revision `ActivationFailed` about 10 minutes later.
  `--fail-fast=false` keeps waiting for Azure's verdict. `bh release` on Container Apps fails fast
  too: in the real-cloud run a missing image and a crashing container each failed within a minute,
  and the Container Apps tests took 4 minutes instead of 23.

### Fixed

- **`bh aca` system logs.** A message with a line break no longer prints a stray `.` line, and
  `az`'s own entries ("Connecting to the events collector...") are no longer shown as the
  revision's.

## [0.1.16] — 2026-12-09 — Terraform coverage and bh-made release tags

Terraform test coverage you can enforce, and release tags made by bh itself, so infra-nexus can version and tag its releases the same way build-helpers does.

### Added

- **`bh changelog tag [COMMIT]`** tags a release `v<version>`, annotated with its changelog title,
  and pushes the tag; `--check` is the version gate, failing when the version is already released
  on another commit. It replaces build-helpers' own `tools/release-tag.sh`, so other repositories
  can tag their releases the same way.
- **`bh tf coverage [ROOT...]` measures Terraform test coverage**, which Terraform has no tool
  for: every directory with `.tf` files needs tests, and every variable `validation` rule needs a
  test run that triggers it (`expect_failures`). Each directory is one line with its counts, gaps
  are listed under it, and any gap fails the command. It reads files only, so it needs no
  terraform or network.

### Changed

- **`bh changelog release` reads plain `VERSION` files** (only `x.y.z`), for repositories with no
  Go or JavaScript code to hold the version, and creates the entry for an unreleased version that
  has none yet, such as a first release.
- **Installing `bh` needs Go 1.26 or newer** (was 1.22). 1.26 is the oldest Go release that still
  gets security fixes, and the fix for an infinite loop in `golang.org/x/text` (GO-2026-5970), which
  `bh tf coverage` reaches through the HCL parser, needs Go 1.25 or newer.

### Fixed

- **`bh k8s validate` no longer fails on Kustomize Components.** A directory whose kustomization
  file is `kind: Component` can't be rendered with `kubectl kustomize` on its own, so it's skipped
  (with its own files) and checked in the overlays that use it. The run says how many it skipped.

## [0.1.15] — 2026-12-08 — Print one line when bh tf fmt-check passes

bh tf fmt-check prints one line when nothing needs formatting, like validate-all and test-all; a failure still shows terraform's diff and the fix, and -v streams the output.

### Changed

- **`bh tf fmt-check` prints one line when it passes** (`==> infra: ok`) instead of echoing the
  `terraform fmt` command, like `validate-all` and `test-all`. A failure still shows terraform's
  diff, indented under `==> infra: FAILED`, and the fix. `-v` (`--verbose`) streams the output.

## [0.1.14] — 2026-12-08 — Print a line per directory in multi-directory commands

bh tf validate-all, bh tf test-all and bh k8s validate print one line per directory when it passes, with the tool's own count, and a failing directory's full output. -v streams everything as before, and in GitHub Actions each passing directory's output is kept in a collapsed log group.

### Changed

- **`bh tf validate-all`, `bh tf test-all` and `bh k8s validate` print a line per directory.** A
  passing directory is `==> modules/aws/eks: ok (3 passed)` instead of all of terraform's or
  kubeconform's output; a failing one still shows its full output, indented under
  `==> ...: FAILED`. `-v` (`--verbose`) prints everything as it happens, as before. In GitHub
  Actions, each passing directory's output is kept in a collapsed log group.

## [0.1.13] — 2026-12-08 — Validate manifests and Kustomize output against the Kubernetes schemas

A new `bh k8s validate` checks manifests against the Kubernetes API schemas with kubeconform: it renders Kustomize directories first, pins the schemas to a Kubernetes version, and lists every invalid directory.

### Added

- **`bh k8s validate [FILE|DIR...]`:** validates manifests against the Kubernetes API schemas with
  `kubeconform -strict`. Kustomize directories are rendered with `kubectl kustomize` first, and
  other `.yaml` files are checked as they are. `--kubernetes-version` pins the schemas,
  `--schema-location` and `--ignore-missing-schemas` handle custom resources. Every failure is
  listed, and finding no manifests fails.

## [0.1.12] — 2026-12-08 — Run every directory's Terraform tests

A new `bh tf test-all` runs `terraform test` in every directory under a root that has Terraform tests, lists every directory that fails, and fails when it finds no tests at all.

### Added

- **`bh tf test-all [ROOT]`:** runs `terraform init -backend=false` and `terraform test` in every
  directory under ROOT that has Terraform test files (`*.tftest.hcl` next to the `.tf` files or in
  `tests/`), keeps going after failures and lists every failing directory. Finding no tests at all
  fails, so a pipeline step can't pass by testing nothing.

## [0.1.11] — 2026-12-08 — Run Jobs to completion; test environments from infra-nexus

A new `bh k8s job-run` runs a Kubernetes Job from a manifest and waits until it completes or fails, with the failed pods' exit codes and logs. The real-cloud test environments now come from infra-nexus, and release pull requests show what was prepared.

### Added

- **`bh k8s job-run FILE`:** creates the Job in a manifest and waits until it completes or fails,
  for smoke tests and migrations. Unlike `kubectl wait`, it fails as soon as the Job fails, prints
  each failed pod's exit codes and the failed pods' last log lines, and with `--fail-fast` stops at
  a pod that can't pull its image. A fixed-name Job replaces the previous run; the succeeded pod's
  logs go to stdout.

### Changed

- **Release pull requests show what was prepared.** Each time the Prepare release workflow writes
  or grows the changelog entry, it comments on the release pull request with the entry and the
  change files it took. Change files merged after the release was prepared still join it, but now
  as a "Release x.y.z grew" comment, so a release can't silently ship more than was reviewed.
- **The reference environments' Terraform moved to infra-nexus.** `testenv/` no longer holds
  Terraform: `make testenv-*` and `make e2e-*` fetch infra-nexus's `environments/bh-e2e` at the
  commit pinned in the Makefile (`NEXUS_REF`) into `testenv/.nexus`, and run it there. The
  environments create the same resources with the same names. The bootstraps are applied from an
  infra-nexus clone; existing bootstrap state has to be copied there first (see the
  reference environments guide). `delete-task-definitions.sh` moved to `testenv/`.

## [0.1.10] — 2026-12-03 — Every command tested; releases from change files

Every command is now tested end to end, and releases are prepared from change files: a new
`bh changelog` group and a Prepare release workflow replace version-bump pull requests. The other
commands behave as before, apart from one corrected help text.

### Added

- **Command tests.** Every command is now tested the way a pipeline runs it: through the real
  command tree, with flags, environment variables, stdin, output and exit codes. The external tools
  (`aws`, `az`, `kubectl`, `docker`, `git`, `terraform`, …) are fakes from the new `internal/clitest`
  package, the only programs on `PATH`, so a test can never reach a real cloud. Coverage went from
  56% to 86% of statements (75 tests to 142).
- **Coverage floor.** `tools/coverage.sh` runs the tests with coverage and fails below the floor in
  `tools/coverage-floor` (85%). `make check` and CI run it.
- **`bh changelog`.** `check` makes sure every pull request adds a change file to `changes/`, and
  `release` turns those files into the next version and its `CHANGELOG.md` entry. It reads a Go
  `const Version` or a JavaScript `APP_VERSION`, tells released versions from git tags or, for
  sites without tags, from another branch, and with `--allow-empty` makes a maintenance release
  when there are no change files.

### Changed

- **Releases no longer need a version-bump pull request.** Each pull request describes itself in a
  change file instead of editing the version or the changelog, so pull requests don't conflict.
  Opening the pull request from `development` into `master` prepares the release: the Prepare
  release workflow bumps the version, writes the changelog entry and checks the result.

### Fixed

- **`bh release --region` help.** It said ECS deploys default to the registry's region. Only EKS
  does (as the docs already said); ECS uses the aws CLI's configuration, so an ECR in one region can
  serve a service in another.

## [0.1.9] — 2026-12-03 — Docs: README, command reference and code reference fixes

Documentation only: nothing changes in `bh` itself.

### Fixed

- **Command reference: placeholders in help text.** Help text was rendered as Markdown without
  escaping, so `<registry>/<name>:<tag>` was dropped as HTML on four pages (`bh`, `docker push`,
  `docker tag-name`, `release deploy`). Help text now appears exactly as typed; text between
  backticks is still code, and Cobra's tab-indented completion examples are code blocks.
- **Code reference: order.** Pages listed declarations alphabetically and moved functions under the
  type they return, so constants appeared reversed and functions were scattered; unexported
  constructors of exported types were listed twice. Each group is now in source order (by file, then
  line), functions stay under Functions, and methods sit under their type. A test checks every
  package's page.

### Changed

- **README** follows the concatn8 README layout: header with badges and docs-site screenshots, an
  *At a glance* table (version, tests and coverage, real-cloud results, install), using and
  developing sections, and credits.
- **Help text and code pages** are documented: help text shows as typed (`adding-commands.md`), and
  code pages follow the source order, so declarations go in the order they should be read
  (`code-reference.md`, `CLAUDE.md`).

## [0.1.8] — 2026-12-02 — Container Apps failures, and Azure tested

The first real-cloud runs on Azure. AKS passed all five scenarios. Container Apps showed three bugs
in `bh` when a canary fails, fixed here ([#15](https://github.com/ccn8-caleb/build-helpers/issues/15)).

### Fixed

- **Container Apps: a revision that can't start now fails the deploy.** Container Apps marks a
  revision `ActivationFailed` when it gives up on it (about 10 minutes for a missing image or a
  crashing container). That state isn't in the API reference, so `bh` treated it as still in
  progress and waited until `--timeout`, then said only "gave up waiting". Failing sooner than
  Azure's 10 minutes is [#17](https://github.com/ccn8-caleb/build-helpers/issues/17).
- **Container Apps: system logs on failure.** `bh` asked `az` for one revision's system logs as
  text, and `az` supports neither (`--revision not supported for system logs`, `only json logs
  supported for system logs`), so a failed deploy explained nothing. It now reads the app's system
  logs as JSON and prints the failed revision's entries.
- **`bh release cleanup` and `bh aca scale --min-replicas 0` after a failed canary.** Scaling to
  zero waited for the new revision to become ready, which a revision with a broken image never does,
  so cleanup failed at its timeout exactly when it was needed. At 0 it now waits only until the
  revision is provisioned. When the minimum is already the count asked for, nothing is changed
  (it used to create a revision anyway).

### Changed

- **Real-cloud tests:** the failure scenarios now fail if `bh` only timed out or couldn't read the
  system logs, instead of accepting any exit 1. That's what let the Container Apps bugs pass.
- **Azure reference environment:** the AKS node defaults to `Standard_D2s_v4`. `Standard_B2s`
  wasn't offered in eastus to a new subscription, and sizes vary by subscription and region.
- **Reference environments guide:** registering Azure's resource providers on a new subscription,
  checking VM sizes and quota, timings for all four targets, and where Terraform state lives.

## [0.1.7] — 2026-12-02 — Reference environments and real-cloud tests

Terraform for small, short-lived AWS and Azure environments with every `bh release` target, and
end-to-end tests that run real releases against them. Nothing changes in `bh` itself. On AWS, all
five scenarios have passed against real ECS and EKS; Azure hasn't been run yet.

### Added

- **Reference environments** (`testenv/aws`, `testenv/azure`): ECR, ECS Fargate and EKS on AWS; ACR,
  Container Apps and AKS on Azure, each target switchable. They output `bh`'s pipeline variables
  and double as examples of what each target needs.
- **Real-cloud tests:** `make e2e-aws` and `make e2e-azure` create an environment, run five release
  scenarios against every target (including a missing image and a crashing container), and always
  destroy it. A manually started GitHub workflow does the same through OIDC, with one-time
  bootstrap templates for the cloud identities.
  `make testenv-aws-down` also deletes the task definition revisions `bh` registers, which
  Terraform doesn't know about, so a run leaves nothing behind.
- **CI** checks the templates with `bh tf fmt-check` and `bh tf validate-all` on every push.
- **Tagged for Kintsugi's policy:** every resource that takes tags carries `env` (default `e2e`),
  `owner` and `managed-by`, so the environments pass Kintsugi's `tf-required-tags` rule and cost
  reports can tell test spend apart.
- **Short-lived local credentials from OpenBao:** `E2E_SECRETS=openbao make e2e-aws` gets one
  run's cloud credentials from Kintsugi's OpenBao (its AWS and Azure secrets engines) for the same
  restricted identities CI uses, and revokes them afterwards.

## [0.1.6] — 2026-12-02 — Kubernetes on AKS and EKS

`bh release` now deploys to Kubernetes as well: on AKS and EKS, with credentials fetched for each
command, or on any cluster through a kubeconfig context. That completes the targets the old
docker-tools scripts were meant to reach.

### Added

- **`bh kubernetes deploy`** sets a deployment's image and waits for the rollout as
  `kubectl rollout status` judges it. It fails at once when a new pod can't pull its image or keeps
  crashing, and prints the crashed container's last log lines. Rollbacks are detected.
- **`bh kubernetes scale`** sets the replica count and waits for it.
- **`bh kubernetes kubeconfig`** fetches AKS or EKS credentials into a new kubeconfig file, leaving
  yours untouched, and switches AKS clusters with Entra ID sign-in to the Azure CLI's sign-in.
- **`bh release` on Kubernetes:** an Azure registry with a cluster means AKS; `DEPLOY_TARGET=k8s`
  with a cluster means EKS; `KUBE_CONTEXT` deploys in an existing context. Canary and cleanup scale
  the deployment, and cleanup stops it fully at 0 replicas.

## [0.1.5] — 2026-12-02 — Azure Container Apps

`bh release` now deploys to Azure Container Apps as well as Amazon ECS, from the same pipeline
variables, plus a `CONTAINER_GROUP` for the resource group.

### Added

- **`bh aca`:**
  - `deploy` updates one container of an app to a new image and waits until the new revision is
    provisioned, ready and healthy. On failure it prints the revision's system logs.
  - `scale` sets the minimum replica count; `wait` waits for a revision created elsewhere.
- **`bh release` on Container Apps:** an Azure registry without a cluster deploys to Container Apps.
  Canary mode sets the minimum replicas with the image, and back to 0 on failure. `cleanup` scales
  the app to zero: Container Apps can't fully stop an app, so a request can still start it.

## [0.1.4] — 2026-12-02 — ECS deploys and bh release

Deploy container images to Amazon ECS and wait until they're running, and run a whole release
(push, deploy, clean up) from pipeline variables in GitLab CI/CD or GitHub Actions. This replaces
the old docker-tools release scripts for ECS.

### Added

- **`bh ecs`:**
  - `deploy` registers a new task definition revision with the image (everything else unchanged),
    updates the service and waits for the rollout. It prints service events while waiting, detects
    circuit-breaker failures and rollbacks, and on failure lists why the new tasks stopped.
  - `scale` sets a service's desired count and waits for it; `wait` waits for a rollout started
    elsewhere.
- **`bh release`:** `push`, `deploy` and `cleanup` for a container release, configured through
  pipeline variables. The deploy job recomputes the generated tag, so nothing is passed between
  jobs. Canary mode scales a pre-environment up for the deploy and back to 0 if it fails;
  `cleanup` switches it off afterwards. The deploy target is worked out from the registry (ECS for
  AWS); Azure Container Apps and Kubernetes are planned.
- **GitLab CI/CD guide** with a complete pre-staging → staging → production pipeline, and an ECS
  section in the GitHub Actions guide.

## [0.1.3] — 2026-12-02 — Docker helpers and a code reference

The first building blocks for shipping containers from GitLab CI/CD or GitHub Actions to any cloud:
registry login, image tags every job agrees on, and pushes, all configurable from pipeline
variables.

### Added

- **`bh docker`:**
  - `login` logs in to Amazon ECR, Azure Container Registry, Google Artifact Registry or any
    other registry, picking the method from the registry host. Passwords only ever travel on stdin.
    GitLab's own registry and ghcr.io work without extra credentials.
  - `tag-name` prints a tag such as `feature-login__1a2b3c4d-42` from the branch, commit and
    pipeline number. Every job in a pipeline gets the same tag, so deploy jobs can compute what
    the build job pushed.
  - `push` tags a built image and pushes it under one or more tags (`auto` for the generated one),
    printing only the pushed references to stdout.
- **Settings from environment variables:** flags such as `--registry` and `--source` fall back to
  pipeline variables (`DOCKER_REGISTRY_URI`, `SOURCE_IMAGE`, …), so a pipeline sets them once. An
  explicit flag still wins, and `--help` names each variable.
- **GitLab CI/CD support:** commands that need the branch, commit or pipeline number read them from
  GitLab or GitHub variables alike, or from the git checkout locally.
- **Code reference on the docs site:** every Go package, type and function, generated from the
  source and its doc comments, with links to each declaration's source line. A test makes sure
  every exported identifier is documented, so the reference stays complete.

### Fixed

- **A missing required flag now exits `2`** (invalid usage) like every other usage error, instead
  of `1`.

## [0.1.2] — 2026-12-01 — Static site helpers

A new `bh static` group (alias `web`) takes over the `tools/stamp-deploy.sh` script that the
concatn8 apps each carried a copy of.

### Added

- **`bh static stamp SITE_DIR BUILD`** prepares a static PWA for deployment: `?v=BUILD` on page
  assets, the manifest and every relative ES module import (including bare and dynamic
  imports), the build and date in the version file, an `app-version` meta on every page, and
  the service worker's version and precache list. `--exclude` leaves large folders out of the
  precache and `--version-ext` picks which precached files get `?v=`. On Reibun, Kanji Nexus,
  Avalon and Shaberi it produces the same files as their scripts did.
- **`bh static version-check`** fails if the app's `APP_VERSION` has no `## [x.y.z]` entry in
  CHANGELOG.md, and prints the version.

## [0.1.1] — 2026-12-01 — Tagged releases

Every release is now a git tag, made automatically, so `go install …/cmd/bh@latest` always installs
what's on `master`, and any earlier release can still be installed by version.

### Added

- **Automatic release tags:** each push to `master` is tagged `v<version>` once the checks pass.
  `go install github.com/ccn8-caleb/build-helpers/cmd/bh@v0.1.1` installs a specific release.
- **Version gate:** a push or pull request to `master` fails its checks if the version has already
  been released, so every change to `master` comes with a version bump and a changelog entry.

### Fixed

- **`bh --version` for tagged installs** now says `release v0.1.1` instead of `dev build`. The
  v0.1.0 tag predates this fix, so a binary installed from it still says `dev build`.

## [0.1.0] — 2026-12-01 — Alpha

The first release of `bh` and its documentation site. The commands below work today. Much of
the internals is still to be built out, so expect changes between 0.1.x releases.

### Added

- **`bh github`** (alias `gh`), for GitHub Actions:
  - `output` and `env` write step outputs and env vars, with multi-line values in heredoc form
    and `KEY=-` to read a value from stdin.
  - `summary` appends Markdown to the job summary.
  - `comment` posts a PR comment, and with `--marker` keeps a single comment that later runs
    edit in place.
- **`bh terraform`** (alias `tf`):
  - `fmt-check` fails with a fix hint when files need formatting.
  - `validate-all` runs `init -backend=false` and `validate` in every directory with `.tf` files.
  - `plan-summary` lists a plan's creates, updates, replacements and destroys as text or
    Markdown, and `--deny-destroy` fails the run when anything would be deleted or replaced.
- **`bh kubernetes`** (alias `k8s`):
  - `rollout-wait` waits on several deployments, statefulsets and daemonsets in parallel.
  - `image-lint` flags `:latest` and untagged images, and with `--require-digest` any image not
    pinned to a digest.
- **The command line:** the same exit codes everywhere (`0` success, `1` a check failed, `2`
  invalid usage), "did you mean" suggestions for typos, and `bh --version`.
- **Shell completion** for bash, zsh, fish and PowerShell, including live Kubernetes namespaces,
  contexts and workloads.
- **Documentation site** at [build-docs.concatn8.com](https://build-docs.concatn8.com): guides,
  "how it works" pages for each group, and a command reference generated from the code.
  `make docs` runs a live preview that rebuilds itself as the code changes.
- **CI and deployment:** formatting, vet and tests on every push and pull request. Pushes to
  `master` also publish the docs site. Tests fail on any broken link or anchor in the docs.
