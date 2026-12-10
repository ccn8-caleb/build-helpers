# Terraform helpers

`bh terraform` (alias `tf`) runs the checks and tests most Terraform pipelines need and turns plans into
something a reviewer can read at a glance. All commands call the `terraform` binary on your `PATH`.
Source: `tasks/terraform/`.

## Formatting check

[`bh terraform fmt-check [DIR]`](/reference/bh/terraform/fmt-check/) runs
`terraform fmt -check -recursive -diff` in `DIR` (default `.`), as a shortcut for
[`bh run`](run.md) with that command line. A pass is one line with its duration:

```text
==> infra: ok in 0.1s
```

If anything needs formatting, the command shows terraform's diff of what would change, indented
under `==> infra: FAILED (exit 3) in 0.1s`, and fails with exit `1` and the fix:

```text
bh terraform fmt-check: files need formatting; run: terraform fmt -recursive infra (exit status 3)
```

If terraform isn't on the `PATH`, it says so instead. `-v` (`--verbose`) prints terraform's output
as it happens. In GitHub Actions, a pass's output is kept in a collapsed log group.
`--report FILE` (or `BH_REPORT`) adds a `terraform fmt` record of the run to a JSON report, in
[`bh run`'s format](run.md#reports).

## Validate every module

[`bh terraform validate-all [ROOT]`](/reference/bh/terraform/validate-all/) validates every
Terraform configuration under `ROOT`, not only the root module. It's a shortcut for
[`bh run --each`](run.md) over the directories it finds, with a fixed terraform command line, so it
reports durations and [records](run.md#reports) the same way.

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

**Output.** Each directory is one line with its duration when it passes. A directory that fails
gets its full output, `init` included, indented under it, with the exit code of the command that
failed:

```text
==> modules/aws/ecs-fargate: ok in 1.7s
==> modules/aws/eks: FAILED (exit 1) in 1.9s
    + terraform init -backend=false -input=false -no-color
    ...
    + terraform validate -no-color
    Error: Unsupported argument
    ...
==> modules/aws/network-public: ok in 1.8s
bh terraform validate-all: 1 of 3 directories failed validation:
  modules/aws/eks
```

`-v` (`--verbose`) prints every tool's output as it happens instead. In GitHub Actions, each
passing directory's output is kept in a collapsed log group, so the job log has all of it without
showing it; failures are printed in the open as above.

**Report.** `--report FILE` (or `BH_REPORT`) adds a record of each command to a JSON report, in
[`bh run`'s format](run.md#reports): an `init` and a `validate` record per directory, or only the
`init` when it fails. They share one `run_id`, and the `init` record shows how long the provider
downloads took. If every directory is valid but a record couldn't be written, bh says why and exits
`1`. In CI, terraform also gets `TF_IN_AUTOMATION=1` and `TF_INPUT=0`, as under `bh run`.

## Run every directory's tests

[`bh terraform test-all [ROOT]`](/reference/bh/terraform/test-all/) runs `terraform test` in
every directory under `ROOT` (default `.`) that has Terraform tests: modules, environments, root
configurations. Like [validate-all](#validate-every-module), it's a shortcut for
[`bh run --each`](run.md) over the directories it finds, so it reports durations and
[records](run.md#reports) the same way.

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

**Output** is as for [validate-all](#validate-every-module), with terraform's counts on each line,
failures included:

```text
==> modules/aws/ecs-fargate: ok in 1.4s (4 passed, 0 failed)
==> modules/aws/eks: FAILED (exit 1) in 2.0s (2 passed, 1 failed)
    ...
```

`-v` prints everything as it happens. `--report FILE` (or `BH_REPORT`) records an `init` and a
`test` record per directory, the `test` record with terraform's counts in its `summary`.

It exits `0` when every directory's tests pass, `1` when any fail or none are found, and `2` on
bad usage. A directory without tests is skipped here: [coverage](#measure-test-coverage) is the
check that fails on it.

## Measure test coverage

Terraform has no coverage tool, so
[`bh terraform coverage [ROOT...]`](/reference/bh/terraform/coverage/) measures the two things
that can be counted from the configuration and test files:

- **Directory coverage:** every directory with `.tf` files has tests.
- **Validation coverage:** every `validation` rule on a variable has a test run that triggers it.
  Rejecting bad input at plan time, before it fails late in the cloud, is much of what plan-only
  tests are for, so each rule should be shown to work.

```sh
bh tf coverage modules environments
```

From infra-nexus, before its Azure environments had tests:

```text
==> modules/aws/ecs-fargate: ok (3 runs, 2 of 2 validation rules)
==> modules/aws/eks: ok (3 runs, 2 of 2 validation rules)
==> modules/aws/github-oidc-role: FAILED (4 runs, 1 of 2 validation rules)
    var.max_session_duration: 1 validation rule, 0 runs expecting it to fail
==> modules/aws/network-public: ok (4 runs, 2 of 2 validation rules)
==> environments/bh-e2e/aws: ok (2 runs)
==> environments/bh-e2e/azure: FAILED (0 runs)
    no tests: add tests/*.tftest.hcl
==> environments/bh-e2e/bootstrap/aws: ok (1 run)
==> environments/bh-e2e/bootstrap/azure: FAILED (0 runs, 0 of 1 validation rules)
    no tests: add tests/*.tftest.hcl
    var.openbao_graph_permission: 1 validation rule, 0 runs expecting it to fail
coverage: 6 of 8 directories tested, 7 of 9 validation rules tested
bh terraform coverage: 4 gaps in coverage
```

**How it works**

1. **Discovery:** the same walk as [validate-all](#validate-every-module), under each `ROOT`
   (default `.`).
2. **Directory coverage:** a directory is tested when it has a `*.tftest.hcl` file next to its
   `.tf` files or in its `tests` folder, where `terraform test` looks by default.
3. **Validation coverage:** it reads each `variable` block's `validation` blocks, and each test
   `run` block's `expect_failures`. A variable with *n* rules needs *n* runs that name it
   (`expect_failures = [var.name]`), since `expect_failures` names the variable, not the rule. A run
   that names a variable twice counts once.
4. **Every gap is listed,** under its directory, then the totals, and any gap fails the command.

It reads files only: no terraform, providers or network. It doesn't run the tests (that's
[test-all](#run-every-directorys-tests)), and it doesn't measure what they assert about each
resource. It skips `.tf.json` and `.tftest.json` files, and `check` blocks and resource
`precondition`s, which `expect_failures` can also name.

It exits `0` with no gaps, `1` with any gap, no Terraform directories, or a file it can't parse,
and `2` on bad usage.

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
