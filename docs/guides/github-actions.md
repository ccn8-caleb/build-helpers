# Using ci in GitHub Actions

These workflows show the helpers working together. Copy the pieces you need.

> Action versions here (`actions/checkout@v4`, ...) were current when this page was written. Use
> the latest major versions when you copy them.

## Installing ci in a job

`ci` is a plain Go program, so the simplest install is `go install`:

```yaml
- uses: actions/setup-go@v5
  with:
    go-version: "1.22"
- run: go install github.com/concatn8/build-helpers/cmd/ci@latest
```

`setup-go` puts `$(go env GOPATH)/bin` on the `PATH`, so later steps can run `ci` directly. Pin
a tag instead of `@latest` once the repository has releases.

> This assumes the repository is published at `github.com/concatn8/build-helpers`, the module path
> in `go.mod`. If it lives somewhere else, change both. To use it from the same repository, build
> from the checkout instead: `go build -o "$RUNNER_TEMP/ci" ./cmd/ci && echo "$RUNNER_TEMP" >> "$GITHUB_PATH"`.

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
  pull-requests: write          # for ci gh comment

jobs:
  plan:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with:
          go-version: "1.22"
      - uses: hashicorp/setup-terraform@v3
        with:
          terraform_wrapper: false   # keep `terraform show -json` output clean
      - run: go install github.com/concatn8/build-helpers/cmd/ci@latest

      - run: ci tf fmt-check infra
      - run: ci tf validate-all infra

      - name: Plan
        working-directory: infra
        run: terraform init -input=false && terraform plan -input=false -out tfplan

      - name: Report plan
        env:
          GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}
        run: |
          ci tf plan-summary -p tfplan -C infra -o markdown > plan.md
          ci gh summary plan.md
          ci gh comment --marker tf-plan -F plan.md

      - name: Block destroys
        run: ci tf plan-summary -p tfplan -C infra --deny-destroy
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
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with:
          go-version: "1.22"
      - run: go install github.com/concatn8/build-helpers/cmd/ci@latest

      # (configure kubectl credentials for your cluster here)

      - name: Lint manifests
        run: ci k8s image-lint --require-digest k8s/

      - run: kubectl apply -n prod -f k8s/

      - name: Wait for rollouts
        run: ci k8s rollout-wait -n prod --timeout 10m deploy/api deploy/worker sts/db
```

`rollout-wait` waits on all three in parallel and fails the job if any of them doesn't finish in
time. See [how it works](../helpers/kubernetes.md#wait-for-rollouts).

## Passing values between steps

```yaml
- id: meta
  run: ci gh output image-tag=${GITHUB_SHA::7} build-date=$(date -u +%F)
- run: docker build -t app:${{ steps.meta.outputs.image-tag }} .
```

Multi-line values, like release notes, are safe too:

```yaml
- id: notes
  run: git log --oneline "$(git describe --tags --abbrev=0)"..HEAD | ci gh output notes=-
```
