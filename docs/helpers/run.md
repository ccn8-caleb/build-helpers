# Running any command

[`bh run [flags] -- COMMAND [ARG...]`](/reference/bh/run/) runs a command exactly as you typed it,
and adds what bh gives a wrapped tool: a status line with its duration, a JSON record of how it
went, the same command in many directories, and automation defaults in CI. Why it works this way:
[decision 004](../decisions/004-wrap-tools-with-bh-run.md). Source: `tasks/run/`, on
`internal/runner/`, which [`bh terraform fmt-check`](terraform.md#formatting-check),
[`validate-all`](terraform.md#validate-every-module) and
[`test-all`](terraform.md#run-every-directorys-tests) also run on.

```sh
bh run -- terraform test -filter=tests/eks.tftest.hcl -verbose
bh run --each 'modules/*/*' --report bh-report.json -- terraform test
bh run -C infra --name plan -- terraform plan -out tfplan
bh run -- kubectl rollout status deploy/api -n prod
```

Everything after `--` belongs to the command: its arguments, flags, environment and stdin reach it
unchanged, so `terraform` and `kubectl` work the way their own docs say. bh's flags go before
`--`. Without the `--`, bh stops with a usage error (exit `2`) instead of guessing which flags are
whose.

## Output

On a terminal the command's output streams as usual, prompts included, between a header and a
result line:

```text
==> terraform test
...terraform's own output...
==> terraform test: ok in 4.2s (3 passed, 0 failed)
```

In CI each run is one status line. On GitHub Actions a pass's output is in a collapsed log group;
elsewhere it's left out. A failure always shows the output, indented under its line:

```text
==> terraform test: FAILED (exit 1) in 0.9s (1 passed, 1 failed)
    ...terraform's output...
```

A command ended by a signal says which one: `==> make: FAILED (exit 143, SIGTERM) in 30.0s`.

`-v` (`--verbose`) streams the output in CI too, and `-q` (`--quiet`) keeps only the status lines
and failures on a terminal.

The note in brackets is the tool's own summary, when bh recognises it:

| Command | Summary |
| --- | --- |
| `terraform test`, `tofu test` | passed, failed, skipped |
| `terraform plan` | to add, to change, to destroy (`No changes.` gives zeros) |
| `terraform apply`, `terraform destroy` | added, changed, destroyed |

bh reads them from the human-readable output, colours included, so a run with `-json` has none.

## Exit codes

Without `--each`, bh exits with the command's own code. A command that a signal ended exits
`128` plus the signal's number (`143` for SIGTERM), and one that isn't on the `PATH` exits `127`,
as in a shell. If the command passed but its record couldn't be written to the report, bh says why
and exits `1`.

`terraform plan -detailed-exitcode` (and tofu's) exits `2` when the plan has changes and `1` when it
fails. bh counts the `2` as a pass with changes, not a failure: the status line says `changes`
instead of `ok`, the record's outcome is `changes`, and bh exits `2` too, so a pipeline can still
branch on it:

```text
==> terraform plan: changes in 3.1s (1 to add, 0 to change, 0 to destroy)
```

## Many directories

`--each PATTERN` runs the command in every directory matching the glob, one at a time and in sorted
order; repeat it for more patterns (a directory matched twice runs once). Files that match are
skipped. With `-C DIR`, the patterns are relative to `DIR`.

```text
::group::modules/aws/ecs-fargate: terraform test: ok in 1.4s (4 passed, 0 failed)
==> modules/aws/eks: terraform test: FAILED (exit 1) in 1.4s (2 passed, 1 failed)
    ...
::group::modules/aws/network-public: terraform test: ok in 1.4s (3 passed, 0 failed)
bh run: terraform test failed in 1 of 3 directories:
  modules/aws/eks
```

Every directory runs, even after one fails, and gets its own status line and record. bh exits `1`
if any failed, and `0` with `==> terraform test: ok in all 3 directories` if none did. With
`plan -detailed-exitcode`, it exits `2` when some directories have changes and none failed, and
lists them:

```text
==> terraform plan: changes in 1 of 3 directories:
  environments/prod
```

A pattern
that matches no directory fails too: a check that ran nowhere hasn't passed.

## Automation defaults

In CI, bh adds environment variables that make a known tool behave for a pipeline, unless they're
already set. Outside CI it adds nothing, so a run on a terminal behaves like the tool on its own.

| Tool | Variables |
| --- | --- |
| `terraform`, `tofu` | `TF_IN_AUTOMATION=1` (drops the "next steps" hints written for people), `TF_INPUT=0` (a missing variable fails instead of waiting for an answer) |

## Reports

`--report FILE` (or `BH_REPORT`) adds a record of each run to a JSON report, creating it if needed.
Point every step of a job at the same file to get one report per job. bh refuses to touch a file
that isn't a bh report, or is one of another schema version.

```json
{
  "schema": 1,
  "records": [
    {
      "name": "terraform test",
      "run_id": "5f0c9a2e7d41b388",
      "command": ["terraform", "test", "-filter=tests/eks.tftest.hcl", "-var"],
      "omitted_args": 1,
      "dir": "modules/aws/eks",
      "started": "2026-12-10T09:30:00Z",
      "duration_ms": 1407,
      "exit_code": 1,
      "outcome": "failed",
      "summary": {"passed": 2, "failed": 1},
      "bh_version": "0.1.18",
      "bh_build": "1043b47c2a1e",
      "ci": {
        "platform": "github",
        "pipeline": "212",
        "job": "check",
        "commit": "30ef1ba…",
        "ref": "development",
        "url": "https://github.com/OWNER/REPO/actions/runs/123"
      }
    }
  ]
}
```

| Field | What it holds |
| --- | --- |
| `name` | `--name`, or the command's program and leading words: `terraform plan`, also for `terraform -chdir=infra plan -out tf.plan` |
| `run_id` | The same in every record of one `bh run`, so a summary can tell the directories of one `--each` run from another run of the same name |
| `command` | The program, its leading words, the names of its flags, and the values of the flags bh knows are safe; see below |
| `omitted_args` | How many arguments and flag values were left out of `command` (missing when none) |
| `dir` | The directory it ran in: `-C`'s, or the `--each` match (`.` by default) |
| `started`, `duration_ms` | When it started (UTC, to the second) and how long it took |
| `exit_code`, `outcome` | The command's exit code; `ok`, `changes` (see [Exit codes](#exit-codes)), `failed` (any other non-zero exit) or `error` (it couldn't start; `error` then says why) |
| `signal` | The signal that ended the command, such as `SIGTERM`; missing when none did |
| `summary` | The counts from the table under [Output](#output), when bh recognised them |
| `bh_version`, `bh_build` | The bh that wrote the record, and the commit it was built from (`-modified` when built with uncommitted changes), or its release tag when that's all it knows |
| `ci` | The platform, pipeline number, job, commit, branch or tag, and the run's URL; missing outside CI |

**What a record leaves out.** A command line can carry secrets (`-var token=…`, a URL with a
password, `-pS3cret`), and which words are a flag's value can't be told without knowing the tool.
So `command` keeps:

- the leading words, while they're plain (letters, digits, `.`, `_`, `/`, `-`, not starting with
  `.` or `-`). For terraform and tofu that's the subcommand alone, or two words for `state`,
  `workspace`, `providers` and `metadata`: `terraform apply tf.plan` records `terraform apply`.
- flag names, without their values: `--name`, a one-letter `-n`, and `-name` for terraform, tofu
  and go only. For other tools `-pS3cret` may be a short flag with its value attached, so it's
  left out. After `--`, flags are treated as unknown, as they may belong to another program.
- the values of the flags bh knows are safe, as `-flag=value`, when the value is plain (a URL
  isn't):

| Tool | Flags whose values are kept |
| --- | --- |
| `terraform`, `tofu` | `-chdir`, `-filter`, `-target`, `-replace`, `-var-file`, `-out`, `-test-directory`, `-parallelism`, `-backend`, `-input`, `-lock` |
| `kubectl` | `-n`/`--namespace`, `--context`, `-l`/`--selector`, `-f`/`--filename`, `-k`/`--kustomize`, `-c`/`--container`, `--timeout` |
| `helm` | `-n`/`--namespace`, `--kube-context`, `-f`/`--values`, `--version`, `--timeout` |
| `go` | `-run`, `-tags`, `-timeout`, `-count` |

`kubectl -n prod rollout status deploy/api` records `kubectl -n=prod rollout status deploy/api`;
`terraform plan -var token=s3cret` records `terraform plan -var`, with one omitted argument. Output
isn't recorded either; the tool's own files and pipes carry it, as they did before.

[`bh report summary`](report.md#summary) prints a report as a table, or as markdown for the job
summary. Read reports with `jq` for anything else:

```sh
jq -r '.records[] | select(.outcome == "failed" or .outcome == "error") | "\(.dir): \(.name) exit \(.exit_code)"' bh-report.json
jq '[.records[].duration_ms] | add / 1000' bh-report.json   # seconds spent
```

Two bh processes appending to the same report at the same moment can lose one record; give
parallel jobs their own reports.
