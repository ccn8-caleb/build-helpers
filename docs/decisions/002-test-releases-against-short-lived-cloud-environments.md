# 002 Test releases against short-lived reference environments in each cloud

## Status

Decided (2026-12-02).

## Context

`bh release` deploys to four targets: Amazon ECS, Azure Container Apps, and Kubernetes on AKS and
EKS ([decision 001](001-ship-containers-with-layered-bh-commands.md)). By 0.1.6, each was tested
with fake CLIs in unit tests, and Kubernetes also on a local cluster (minikube), but none against
its real cloud. Several behaviours rest on documented but unverified assumptions:

- what counts as a finished Container Apps rollout;
- that ECS reports `rolloutState` as documented;
- the exact `az aks get-credentials` and `kubelogin` behaviour on clusters with Entra ID sign-in.

Local stand-ins can't settle these. moto doesn't create ECS deployments, there's no free local
Azure, and nothing local fetches real cluster credentials. Testing against the clouds means
creating billed resources, giving CI identities access to two cloud accounts, and keeping
infrastructure code in the repository.

## Criteria

- Tests every target the way a pipeline uses it, through pipeline variables.
- Little standing cost: nothing left running between tests.
- Least access for CI, and no long-lived cloud secrets in GitHub.
- Runnable from a laptop and from CI.
- The templates are useful beyond testing, as an example of what each target needs.
- Little overhead for one maintainer.

## Options

**A. Shared long-lived test environments.** Fast test runs and no create/destroy time, but they
cost money every hour (EKS alone is about $70 a month), drift from their templates, and break
when a run leaves them half-changed.

**B. Short-lived environments, created per run (chosen).** Terraform templates create one small
environment per cloud. A run creates it, tests and destroys it. Runs are slower (EKS and AKS take
10 to 15 minutes to create), but cost only for the hour they exist, and every run starts clean.

**C. Third-party emulators** (LocalStack Pro for EKS and ECS). This costs a licence and still isn't
the real cloud, so it settles none of the open assumptions.

Where the templates live: **in build-helpers, under `testenv/`**, next to the code they test,
rather than in a separate repository with its own releases and CI.

## Decision

Option B, in `testenv/`:

- `testenv/aws` and `testenv/azure` are Terraform templates with every target, each switchable
  (`enable_eks`, `enable_aks`, …). They output bh's pipeline variables. The Kubernetes workload is
  one manifest, applied to both clusters.
- `testenv/e2e` is a Go test behind the `e2e` build tag, so `go test ./...` never touches a cloud.
  It runs five scenarios per target: good canary, good stable deploy, missing image, crash loop,
  and cleanup.
- They run from a laptop (`make e2e-aws`, `make e2e-azure`) and from a manually started GitHub
  workflow. The workflow destroys the environment in a step that always runs.
- CI identities come from one-time bootstrap templates (`testenv/bootstrap/`) and use OIDC,
  restricted to the repository's `e2e` environment.
  - AWS: managed policies for the services used, and IAM only for `bh-e2e-*` roles.
  - Azure: Contributor, plus the right to assign only the two roles the test needs, enforced by a
    role-assignment condition.
- Normal CI checks the templates with `terraform fmt` and `validate` (through `bh tf`) and
  compiles the e2e tests, without cloud access.

## Consequences

- Better: every release can be checked against the real targets before it ships, and the
  templates document what each target needs.
- Worse: a full run takes 30 to 60 minutes and costs a few dollars. Normal CI now installs
  Terraform and downloads providers.
- Risk: a run that dies before destroying leaves billed resources, and on GitHub its Terraform
  state is gone. Everything is tagged `bh-e2e`, and the guide says how to find and remove
  leftovers. A remote state backend would remove this risk, at the cost of bootstrapping one.
  Revisit if leftovers happen.
- The bootstrap gives CI broad rights in the test accounts. Use dedicated test accounts or
  subscriptions, not production ones.

## Input

The maintainer chose, on 2026-12-02: all four targets; both local and GitHub Actions runs; the
templates in build-helpers.
