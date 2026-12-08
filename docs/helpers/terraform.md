# Terraform helpers

`bh terraform` (alias `tf`) runs the checks and tests most Terraform pipelines need and turns plans into
something a reviewer can read at a glance. All commands call the `terraform` binary on your `PATH`.
Source: `tasks/terraform/`.

## Formatting check

[`bh terraform fmt-check [DIR]`](/reference/bh/terraform/fmt-check/) runs
`terraform fmt -check -recursive -diff` in `DIR` (default `.`). A pass is one line:

```text
==> infra: ok
```

If anything needs formatting, the command shows terraform's diff of what would change, indented
under `==> infra: FAILED`, and fails with exit `1` and the fix:

```text
bh terraform fmt-check: files need formatting; run: terraform fmt -recursive infra (exit status 3)
```

`-v` (`--verbose`) prints terraform's output as it happens. In GitHub Actions, a pass's output is
kept in a collapsed log group.

## Validate every module

[`bh terraform validate-all [ROOT]`](/reference/bh/terraform/validate-all/) validates every
Terraform configuration under `ROOT`, not only the root module.

**How it works**

1. **Discovery:** walks `ROOT` and collects every directory that *directly* contains a `.tf` file.
   Hidden directories are skipped, including `.terraform` (the provider and module cache) and
   `.git`.
2. **For each directory, in sorted order:** runs `terraform init -backend=false -input=false`, then
   `terraform validate`. `-backend=false` means no state or cloud credentials are needed, but
   providers are still downloaded, so the runner needs network access or a provider mirror.
3. **Keeps going after failures,** so one run reports every broken directory. It then fails with
   the list:

```text
bh terraform validate-all: 2 of 7 directories failed validation:
  modules/network
  envs/staging
```

Directories run one at a time on purpose: parallel `init` runs can trip over each other when
they share a provider plugin cache.

**Output.** Each directory is one line when it passes. A directory that fails gets its full
output, `init` included, indented under it:

```text
==> modules/aws/ecs-fargate: ok
==> modules/aws/eks: FAILED
    + terraform init -backend=false -input=false -no-color
    ...
    + terraform validate -no-color
    Error: Unsupported argument
    ...
==> modules/aws/network-public: ok
bh terraform validate-all: 1 of 3 directories failed validation:
  modules/aws/eks
```

`-v` (`--verbose`) prints every tool's output as it happens instead. In GitHub Actions, each
passing directory's output is kept in a collapsed log group, so the job log has all of it without
showing it; failures are printed in the open as above.

## Run every directory's tests

[`bh terraform test-all [ROOT]`](/reference/bh/terraform/test-all/) runs `terraform test` in
every directory under `ROOT` (default `.`) that has Terraform tests: modules, environments, root
configurations.

```sh
bh tf test-all              # the whole repository
bh tf test-all modules      # only the modules
```

**How it works**

1. **Discovery:** the same walk as [validate-all](#validate-every-module) (directories that
   directly contain a `.tf` file, hidden ones such as `.terraform` skipped), keeping those with a
   test file, `*.tftest.hcl` or `*.tftest.json`, either next to the `.tf` files or in their
   `tests` folder. Those are the two places `terraform test` looks by default.
2. **For each directory, in sorted order:** `terraform init -backend=false -input=false`, then
   `terraform test`. Tests that use `mock_provider` or `command = plan` need no cloud credentials,
   but `init` still downloads providers. Tests that `apply` against real providers create real
   resources, as `terraform test` always does.
3. **Keeps going after failures** (a failed `init` counts as a failure), then fails with the list:

```text
bh terraform test-all: tests failed in 1 of 6 directories:
  modules/aws/eks
```

4. **No tests found is a failure,** not a pass: a pipeline step that tests nothing because the
   tests moved or the root was mistyped should say so.

**Output** is as for [validate-all](#validate-every-module), with terraform's count on each
passing line: `==> modules/aws/eks: ok (3 passed)`. `-v` prints everything as it happens.

It exits `0` when every directory's tests pass, `1` when any fail or none are found, and `2` on
bad usage.

## Plan summaries

[`bh terraform plan-summary`](/reference/bh/terraform/plan-summary/) reads a plan and reports which
resources it adds, changes, replaces and destroys.

```sh
terraform plan -out tfplan
bh tf plan-summary -p tfplan                    # text, for logs
bh tf plan-summary -p tfplan -o markdown        # for PR comments and job summaries
bh tf plan-summary -p tfplan --deny-destroy     # policy gate
terraform show -json tfplan | bh tf plan-summary --json -
```

**Input:** pass exactly one of `-p, --plan FILE` (a binary plan; `terraform show -json FILE` is run
in `-C, --dir`, default `.`) or `--json FILE` (already-converted plan JSON, `-` for stdin). The
input must be `terraform show -json` *plan* output: anything without a `format_version` field is
rejected.

**How changes are classified.** Each entry in the plan's `resource_changes` has a list of actions:

| Actions in the plan | Counted as | Symbol |
| --- | --- | --- |
| `["create"]` | Create | `+` |
| `["update"]` | Update | `~` |
| `["delete", "create"]` or `["create", "delete"]` | Replace (destroy-then-create or create-before-destroy) | `-/+` |
| `["delete"]` | Destroy | `-` |
| `["no-op"]`, `["read"]` | Not a change; left out | |

**Output formats**

- `text` (default): a `Plan: N to add, N to change, N to replace, N to destroy` line, then one line
  per resource address. A plan with no changes prints `No changes.`
- `markdown`: a `### Terraform plan` heading, the counts in bold, a warning callout when anything
  is destroyed or replaced, and a collapsible `<details>` list per category. Pipe it to
  [`bh gh comment --marker tf-plan`](github.md#pull-request-comments) or
  [`bh gh summary`](github.md#job-summary).

**`--deny-destroy`** prints the summary first, then exits `1` if any resource is destroyed **or
replaced**. Replacement counts because it deletes the existing object, for example a database
instance. Use it as a gate for pipelines that should never destroy anything without a human.

> The summary lists *which* resources change, not attribute-level diffs. For the full diff,
> reviewers should still read `terraform show tfplan`.
