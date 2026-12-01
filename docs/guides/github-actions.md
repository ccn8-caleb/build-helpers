# Using bh in GitHub Actions

These workflows show the helpers working together. Copy the pieces you need.

> Action versions here (`actions/checkout@v7`, ...) were current when this page was written. Use
> the latest major versions when you copy them.

## Installing bh in a job

`bh` is a plain Go program, so the simplest install is `go install`:

```yaml
- uses: actions/setup-go@v7
  with:
    go-version: stable
- run: go install github.com/ccn8-caleb/build-helpers/cmd/bh@latest
```

`setup-go` puts `$(go env GOPATH)/bin` on the `PATH`, so later steps can run `bh` directly.
`@latest` installs the newest release. While `bh` is in alpha, pin a release instead
(`…/cmd/bh@v0.1.0`) so a new release can't change a pipeline under you. See the
[changelog](/changelog/) for what each release changed.

To use `bh` from a checkout of this repository instead (for example to test unreleased changes),
build it in place: `go build -o "$RUNNER_TEMP/bh" ./cmd/bh && echo "$RUNNER_TEMP" >> "$GITHUB_PATH"`.

## Terraform plan on pull requests

On every PR that touches `infra/`, this job checks formatting, validates every module, posts the
plan as a single comment that updates in place, and blocks the PR if the plan destroys anything.

```yaml
name: terraform

on:
  pull_request:
    paths: ["infra/**"]

permissions:
  contents: read
  pull-requests: write          # for bh gh comment

jobs:
  plan:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
      - uses: actions/setup-go@v7
        with:
          go-version: stable
      - uses: hashicorp/setup-terraform@v3
        with:
          terraform_wrapper: false   # keep `terraform show -json` output clean
      - run: go install github.com/ccn8-caleb/build-helpers/cmd/bh@latest

      - run: bh tf fmt-check infra
      - run: bh tf validate-all infra

      - name: Plan
        working-directory: infra
        run: terraform init -input=false && terraform plan -input=false -out tfplan

      - name: Report plan
        env:
          GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}
        run: |
          bh tf plan-summary -p tfplan -C infra -o markdown > plan.md
          bh gh summary plan.md
          bh gh comment --marker tf-plan -F plan.md

      - name: Block destroys
        run: bh tf plan-summary -p tfplan -C infra --deny-destroy
```

Notes:

- `-C infra` makes `plan-summary` run `terraform show` inside `infra/`, where the plan file is.
- Reporting comes before the gate, so reviewers see the plan even when the gate fails.
- `--marker tf-plan` keeps one comment per PR, edited on each push. See
  [how sticky comments work](../helpers/github.md#pull-request-comments).

## Deploy and wait for rollouts

```yaml
jobs:
  deploy:
    runs-on: ubuntu-latest
    environment: production
    steps:
      - uses: actions/checkout@v7
      - uses: actions/setup-go@v7
        with:
          go-version: stable
      - run: go install github.com/ccn8-caleb/build-helpers/cmd/bh@latest

      # (configure kubectl credentials for your cluster here)

      - name: Lint manifests
        run: bh k8s image-lint --require-digest k8s/

      - run: kubectl apply -n prod -f k8s/

      - name: Wait for rollouts
        run: bh k8s rollout-wait -n prod --timeout 10m deploy/api deploy/worker sts/db
```

`rollout-wait` waits on all three in parallel and fails the job if any of them doesn't finish in
time. See [how it works](../helpers/kubernetes.md#wait-for-rollouts).

## Passing values between steps

```yaml
- id: meta
  run: bh gh output image-tag=${GITHUB_SHA::7} build-date=$(date -u +%F)
- run: docker build -t app:${{ steps.meta.outputs.image-tag }} .
```

Multi-line values, like release notes, are safe too:

```yaml
- id: notes
  run: git log --oneline "$(git describe --tags --abbrev=0)"..HEAD | bh gh output notes=-
```
