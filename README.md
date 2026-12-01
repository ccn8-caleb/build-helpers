# build-helpers

One Go binary, `ci`, with CI/CD helper tasks grouped by tool.

**Full documentation: [build-docs.concatn8.com](https://build-docs.concatn8.com)**, published from
`master` on every push. It covers how each helper works, workflow guides, and a command reference
generated from the code. Locally, `make docs` serves a live preview on http://localhost:6060, and
the pages are readable as Markdown in [`docs/`](docs/index.md).

```
ci <group> <command> [flags] [args]
ci --help                    # list groups
ci terraform --help          # list a group's commands
ci tf plan-summary --help    # a command's flags and examples
ci --version
```

Built on [Cobra](https://github.com/spf13/cobra): GNU-style flags (`-n prod`, `--timeout=5m`) work
anywhere on the line, and typos get "did you mean" suggestions.

## Shell completion

```
source <(ci completion bash)              # bash, current shell
ci completion zsh > "${fpath[1]}/_ci"     # zsh, persistent (then restart the shell)
ci completion fish | source               # fish
```

`ci completion <shell> --help` shows persistent setup for each shell. Completion covers groups,
commands and flags, plus: `--format` values, directories for Terraform paths, `.yaml`/`.yml` for
`image-lint`, and live namespaces, contexts and workloads from `kubectl` for `rollout-wait`
(respecting `-n`/`--context` already typed; gives up after 1.5s if the cluster is unreachable).

## Layout

```
cmd/ci/            entry point for the ci binary
cmd/docs/          documentation server (make docs)
internal/app/      root command: lists the enabled groups
internal/cli/      Cobra helpers: groups, exit codes, completion helpers
internal/execx/    running external tools (terraform, kubectl, ...)
tasks/github/      ci github     (alias: gh)
tasks/terraform/   ci terraform  (alias: tf)
tasks/kubernetes/  ci kubernetes (alias: k8s)
```

Exit codes: `0` success, `1` the task ran and found a problem (or errored), `2` bad usage.

## Commands

| Command | What it does |
| --- | --- |
| `ci github output k=v ...` | Append step outputs to `$GITHUB_OUTPUT` (multi-line safe, `k=-` reads stdin) |
| `ci github env K=v ...` | Append env vars to `$GITHUB_ENV` |
| `ci github summary [file ...]` | Append markdown to the job summary |
| `ci github comment --marker NAME` | Post a PR comment, or update the previous one with the same marker |
| `ci terraform fmt-check [dir]` | `terraform fmt -check -recursive -diff` with a clear failure message |
| `ci terraform validate-all [root]` | `init -backend=false` + `validate` in every directory with `.tf` files |
| `ci terraform plan-summary` | Count/list plan changes as text or markdown; `--deny-destroy` gate |
| `ci kubernetes rollout-wait KIND/NAME ...` | `kubectl rollout status` for several resources in parallel |
| `ci kubernetes image-lint [paths]` | Flag `:latest`/untagged images; `--require-digest` for strict pinning |

Outside GitHub Actions, the `github output/env/summary` commands print to stdout instead.

## Example: Terraform plan on a PR

```yaml
- run: terraform plan -out tfplan
  working-directory: infra
- run: ci tf plan-summary --plan tfplan --dir infra --format markdown > plan.md
- run: ci gh summary plan.md
- run: ci gh comment --marker tf-plan --body-file plan.md
  env:
    GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}
- run: ci tf plan-summary --plan tfplan --dir infra --deny-destroy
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
make build   # bin/ci (version stamped from git describe)
make docs    # documentation site on http://localhost:6060
make docs-export  # static site in _site/, as deployed
```
