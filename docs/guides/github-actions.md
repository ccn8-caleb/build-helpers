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
    cache: false
- run: go install github.com/ccn8-caleb/build-helpers/cmd/bh@latest
```

`setup-go` puts `$(go env GOPATH)/bin` on the `PATH`, so later steps can run `bh` directly.
`@latest` installs the newest release. While `bh` is in alpha, pin a release instead
(`…/cmd/bh@v0.1.0`) so a new release can't change a pipeline under you. See the
[changelog](/changelog/) for what each release changed.

`cache: false` is for repositories without Go code of their own: `setup-go` looks for a `go.mod` to cache
by, and warns on every run when there's none. Leave it out if yours has one.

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
          cache: false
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

## Build and push an image

On every push to `main`, build the image and push it to Amazon ECR under a
[generated tag](../helpers/docker.md#generated-tags) and `stable`. AWS credentials come from OIDC,
so no keys are stored in the repository. The registry details are set once in `env`, which `bh`
reads in place of flags.

```yaml
name: image

on:
  push:
    branches: [main]

permissions:
  contents: read
  id-token: write               # OIDC to AWS

jobs:
  push:
    runs-on: ubuntu-latest
    env:
      DOCKER_REGISTRY_URI: ${{ vars.ECR_REGISTRY }}   # 123456789012.dkr.ecr.us-east-1.amazonaws.com
      SOURCE_IMAGE: myapp-api
      TAG: auto,stable
    steps:
      - uses: actions/checkout@v7
      - uses: actions/setup-go@v7
        with:
          go-version: stable
          cache: false
      - run: go install github.com/ccn8-caleb/build-helpers/cmd/bh@latest
      - uses: aws-actions/configure-aws-credentials@v4
        with:
          role-to-assume: ${{ vars.AWS_PUSH_ROLE }}
          aws-region: us-east-1

      - run: docker build -t myapp-api .

      - id: push
        run: |
          refs=$(bh docker push --login)
          bh gh output image="$(echo "$refs" | sed -n 1p)"
```

The last step logs in to ECR, pushes both tags, and records the first pushed reference (the
generated tag) as the step output `image` for later steps or jobs.

For GitHub's own registry, use `ghcr.io/<owner>` as the registry (in lowercase: image paths
can't contain capitals). `bh` logs in with
`GITHUB_ACTOR` and `GITHUB_TOKEN`, but the token has to be passed to the step, and the job needs
`packages: write`:

```yaml
permissions:
  contents: read
  packages: write
...
      - run: bh docker push --login -s myapp-api -r ghcr.io/${{ github.repository_owner }}
        env:
          GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}
```

## Ship to Amazon ECS

[`bh release`](../helpers/release.md) pushes the image and deploys it to an ECS service, waiting
until it's running. If the rollout fails, the log shows the service events and why the tasks
stopped. The deploy step computes the same generated tag the push used, so nothing is passed
between them.

```yaml
    env:
      DOCKER_REGISTRY_URI: ${{ vars.ECR_REGISTRY }}
      SOURCE_IMAGE: myapp-api
      CONTAINER_CLUSTER: myapp-prod
      CONTAINER_SERVICE: myapp-api
    steps:
      # checkout, setup-go, go install bh, configure-aws-credentials as above
      - run: docker build -t myapp-api .
      - run: bh release push
      - run: bh release deploy --timeout 20m
```

For a pre-environment that runs the new image first and is switched off afterwards, see
[canary pre-environments](../helpers/release.md#canary-pre-environments).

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
          cache: false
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

## Use a secret from OpenBao, AWS or Azure

A step can read a secret from a store with GitHub's own short-lived token, so none is stored in the repository's
settings. [Give a pipeline step its secrets](secrets.md) has the setup and the job for each store.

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
