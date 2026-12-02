# build-helpers

One Go binary, `bh`, with CI/CD helper tasks grouped by tool. **Alpha (0.x):** commands and
flags may still change; see [CHANGELOG.md](CHANGELOG.md). Releases follow
[docs/development/releasing.md](docs/development/releasing.md).

**Full documentation: [build-docs.concatn8.com](https://build-docs.concatn8.com)**, published from
`master` on every push. It covers how each helper works, workflow guides, a command reference
generated from the code, and a code reference of every Go package generated from its doc comments. Locally, `make docs` serves a live preview on http://localhost:6060, and
the pages are readable as Markdown in [`docs/`](docs/index.md).

## Install

Needs Go 1.22 or newer. `go install` puts `bh` in `$(go env GOPATH)/bin` (usually `~/go/bin`),
so make sure that's on your `PATH`.

```sh
go install github.com/ccn8-caleb/build-helpers/cmd/bh@latest    # newest release (master)
go install github.com/ccn8-caleb/build-helpers/cmd/bh@v0.1.1    # a specific release
go install github.com/ccn8-caleb/build-helpers/cmd/bh@development  # unreleased work
bh --version
```

From a checkout, `make install` does the same, and `make build` writes `bin/bh`. In GitHub
Actions, see [Using bh in GitHub Actions](docs/guides/github-actions.md).

## Usage

```
bh <group> <command> [flags] [args]
bh --help                    # list groups
bh terraform --help          # list a group's commands
bh tf plan-summary --help    # a command's flags and examples
bh --version
```

Built on [Cobra](https://github.com/spf13/cobra): GNU-style flags (`-n prod`, `--timeout=5m`) work
anywhere on the line, and typos get "did you mean" suggestions.

## Shell completion

```
source <(bh completion bash)              # bash, current shell
bh completion zsh > "${fpath[1]}/_bh"     # zsh, persistent (then restart the shell)
bh completion fish | source               # fish
```

`bh completion <shell> --help` shows persistent setup for each shell. Completion covers groups,
commands and flags, plus: `--format` values, directories for Terraform paths, `.yaml`/`.yml` for
`image-lint`, and live namespaces, contexts and workloads from `kubectl` for `rollout-wait`
(respecting `-n`/`--context` already typed; gives up after 1.5s if the cluster is unreachable).

## Layout

```
cmd/bh/            entry point for the bh binary
cmd/docs/          documentation server (make docs)
internal/app/      root command: lists the enabled groups
internal/cli/      Cobra helpers: groups, exit codes, completion helpers
internal/execx/    running external tools (terraform, kubectl, ...)
internal/ci/       GitLab CI/CD / GitHub Actions detection (branch, commit, pipeline number)
tasks/github/      bh github     (alias: gh)
tasks/terraform/   bh terraform  (alias: tf)
tasks/kubernetes/  bh kubernetes (alias: k8s)
tasks/docker/      bh docker
tasks/ecs/         bh ecs
tasks/aca/         bh aca
tasks/release/     bh release    (push, deploy, cleanup from pipeline variables)
tasks/static/      bh static     (alias: web)
```

Exit codes: `0` success, `1` the task ran and found a problem (or errored), `2` bad usage.

## Commands

| Command | What it does |
| --- | --- |
| `bh github output k=v ...` | Append step outputs to `$GITHUB_OUTPUT` (multi-line safe, `k=-` reads stdin) |
| `bh github env K=v ...` | Append env vars to `$GITHUB_ENV` |
| `bh github summary [file ...]` | Append markdown to the job summary |
| `bh github comment --marker NAME` | Post a PR comment, or update the previous one with the same marker |
| `bh terraform fmt-check [dir]` | `terraform fmt -check -recursive -diff` with a clear failure message |
| `bh terraform validate-all [root]` | `init -backend=false` + `validate` in every directory with `.tf` files |
| `bh terraform plan-summary` | Count/list plan changes as text or markdown; `--deny-destroy` gate |
| `bh kubernetes deploy` / `scale` | Set a deployment's image and wait, failing fast on stuck pods with their crash logs; scale |
| `bh kubernetes kubeconfig` | Fetch AKS or EKS credentials into a new kubeconfig file |
| `bh kubernetes rollout-wait KIND/NAME ...` | `kubectl rollout status` for several resources in parallel |
| `bh kubernetes image-lint [paths]` | Flag `:latest`/untagged images; `--require-digest` for strict pinning |
| `bh docker login` | Log in to ECR, ACR, Google registries or any other, detected from the registry host |
| `bh docker tag-name` | Print a tag (`branch__sha8-build`) that every job in a GitLab or GitHub pipeline agrees on |
| `bh docker push` | Tag a built image and push it under one or more tags; settings can come from CI variables |
| `bh ecs deploy` | New task definition revision with the image, update the service, wait; shows why tasks stopped on failure |
| `bh ecs scale` / `bh ecs wait` | Set a service's desired count and wait for it / wait for a rollout started elsewhere |
| `bh aca deploy` / `scale` / `wait` | Deploy an image to an Azure Container App and wait for its revision; set min replicas |
| `bh release push\|deploy\|cleanup` | A whole container release (canary pre-environments included) from pipeline variables |
| `bh static stamp SITE_DIR BUILD` | Versioned asset URLs, build stamp and service worker precache for a static PWA |
| `bh static version-check` | Fail if the app version has no CHANGELOG.md entry |

Outside GitHub Actions, the `github output/env/summary` commands print to stdout instead.

## Example: Terraform plan on a PR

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

## Adding a group

1. Create `tasks/<name>/` with a `Command() *cobra.Command` built by
   `cli.Group("name", "summary", aliases, subcommands...)`.
2. Add `<name>.Command()` to `NewRoot` in `internal/app/app.go`.
3. Document it in `docs/helpers/<name>.md` (see [adding commands](docs/development/adding-commands.md)).

Conventions for commands:

- Validate positional args with `cli.Args(cobra.NoArgs)` etc. so bad usage exits 2.
- Return `cli.Usagef(...)` for bad input and `cli.Failf(...)` when a check finds problems.
- Write through `cmd.OutOrStdout()` / `cmd.ErrOrStderr()` / `cmd.InOrStdin()` so commands are testable.
- Call external tools via `execx`.
- Add completion: `ValidArgsFunction` for args, `RegisterFlagCompletionFunc`,
  `MarkFlagFilename`/`MarkFlagDirname` for flags (`cli.FixedCompletions` for fixed choices).

## Development

```
make check   # go vet + go test
make build   # bin/bh (bh --version shows the version and commit)
make docs    # documentation site on http://localhost:6060
make docs-export  # static site in _site/, as deployed
make testenv-check  # terraform fmt/validate of the reference environments
make e2e-aws        # real-cloud test: create testenv/aws, run bh release, destroy (billed!)
```

`testenv/` holds Terraform for short-lived AWS and Azure environments with every `bh release`
target, and the end-to-end tests that run against them. See
[reference environments](docs/guides/reference-environments.md).
