# 001 Ship containers with layered bh commands, not a separate tool

## Status

Decided (2026-12-02).

## Context

Container releases were done by `docker-tools`: three bash scripts (`01_push`, `02_deploy`,
`03_cleanup`) queued from GitLab CI/CD. They logged in to a registry, tagged and pushed an image,
deployed it to Amazon ECS (and Azure Container Apps), and scaled pre-environments up for a canary
deploy and back to 0 afterwards. They were configured by about 20 environment variables, set once
per pipeline. The scripts were meant to cover ECS, AKS and eventually EKS from one consolidated
set of variables.

Over time the scripts showed problems that are hard to fix in bash:

- Secrets were echoed into job logs (`set -x` plus diagnostic output).
- A generated tag (`TAG=GIT_BRANCH`) was written to a file the deploy script never read, so
  deploys fell back to the `stable` tag.
- A failed step in the middle of a deploy didn't stop it, and a rollout that never became healthy
  still passed the job. You had to watch the ECS console.
- Several variables could be derived (region, provider, registry name), and some were dead.

build-helpers (`bh`) already provides CI/CD helpers as one Go binary with consistent exit codes,
generated documentation and automatic releases. The question was where the replacement should
live and what shape it should take.

## Criteria

- Keep the consolidated, set-once variable interface pipelines already rely on.
- Work in GitLab CI/CD and GitHub Actions alike.
- Multi-cloud: ECS, Azure Container Apps, and Kubernetes on AKS and EKS.
- Little overhead for one maintainer: CI, releases, docs.
- Each part testable on its own (rule 9 of the AI build rules).
- Easy to change course: splitting out later shouldn't need a rewrite.

## Options

**A. A separate tool for releases.** Its own versioning and stability promise, and a clear
audience. But it would duplicate bh's CLI conventions, process runner, docs site and release
gate, or need a shared module that becomes a third thing to version. Pipelines would install two
binaries.

**B. One `bh release` command that does everything.** Little to build, but it would be an opaque
workflow, much like the scripts it replaces. A team with different conventions couldn't reuse
parts of it, and it wouldn't fit bh's model of small, single-purpose commands grouped by tool.

**C. Layered commands in bh (chosen).** Building-block groups per tool (`bh docker`, `bh ecs`,
later `bh aca` and more `bh k8s`) that are useful on their own with explicit flags, plus a thin
`bh release` group that reads the consolidated pipeline variables and calls them. It reuses all of
bh's infrastructure, and pipelines install one binary.

## Decision

Option C. The release tooling lives in bh as building-block groups plus a thin `bh release`
orchestrator.

- **Flags fall back to the existing variable names** (`DOCKER_REGISTRY_URI`, `SOURCE_IMAGE`,
  `CONTAINER_CLUSTER`, `CONTAINER_SERVICE`, `DEPLOYMENT_MODE`, …) through `cli.FlagEnv`, so
  pipelines keep their configuration. The set was reduced to what can't be derived: the provider
  and region come from the registry host, and cloud credentials come from each cloud's own CLI
  configuration or OIDC, never from bh.
- **bh calls the cloud CLIs (`aws`, `az`, `kubectl`) instead of using SDKs**, as it already does
  for `terraform` and `kubectl`. This keeps the binary small and the dependency list unchanged.
- **The image tag is deterministic per pipeline** (branch slug, commit, pipeline number), so no
  file passes it between jobs.
- **The provider (registry and auth) is separate from the deploy target** (ECS, Container Apps,
  Kubernetes), because AWS can mean ECS or EKS and Azure can mean Container Apps or AKS.
- **Order of work:** registry and push, then ECS with `bh release`, then Azure Container Apps,
  then Kubernetes (AKS, then EKS).

## Consequences

- Better: one install, one docs site, one release process. The building blocks are usable without
  `bh release`. Deploys now wait for the rollout and report why tasks stopped. Secrets never reach
  arguments or logs.
- Worse: the release tooling and the other helpers share one version, so a fix elsewhere also
  produces a release of the deploy code. Pipelines should pin a version (`@vX.Y.Z`) while bh is in
  alpha.
- `bh release` must stay thin: logic belongs in the building blocks.
- **Revisit (and split out, probably as a second binary in the same module) if:** bh adopts cloud
  SDKs and the binary grows a lot; the deploy tooling needs its own stability promise; or others
  start using only the release commands.
- Pipeline templates (a GitHub composite action, a GitLab CI component) can be distributed
  separately from the binary later, without changing this decision.

## Input

The maintainer decided each point in the design discussion of 2026-12-02:

- The variables are the intended interface, consolidated on purpose for multi-cloud use. Keep only
  what's needed, derive the rest.
- GitHub Actions must be supported as well as GitLab.
- Azure had both Container Apps and Kubernetes handling, so both are targets.
- Layered structure in bh, rather than a separate tool or one opaque command.
