# Reports

`bh report` reads the JSON reports that [`bh run`](run.md) and the commands built on it
(`bh terraform fmt-check`, `validate-all`, `test-all`) write with `--report` or `BH_REPORT`. The
report is plain JSON, so `jq` reads it too; these commands do what `jq` doesn't do well
([decision 004](../decisions/004-wrap-tools-with-bh-run.md#chaining)). Source: `tasks/report/`.

## Summary

[`bh report summary [FILE]`](/reference/bh/report/summary/) prints the commands a report records,
in the order they ran, as a table, then a line of totals:

```text
STEP            DIR              OUTCOME  DURATION  DETAILS
terraform init  modules/aws/eks  ok       0.9s
terraform test  modules/aws/eks  FAILED   1.4s      exit 1; 2 passed, 1 failed
terraform plan  envs/prod        changes  3.1s      exit 2; 1 to add, 0 to change, 0 to destroy
make            .                FAILED   30.0s     exit 143 (SIGTERM)
tflint          .                FAILED   0.0s      tflint: not found on PATH

5 commands: 1 ok, 1 with changes, 2 failed, 1 couldn't start; 35.4s in all
```

- **FILE** is the report to read: `BH_REPORT` when it's left out, and `-` for stdin.
- **DETAILS** holds what a record adds to its outcome: why the command couldn't start, its exit
  code and signal when they aren't 0, and the tool's [summary](run.md#output).
- **`UNFINISHED`** is a command that bh didn't see the end of: bh was killed with it, as when a job is cancelled or
  out of memory, or it's still running. Its duration is `?`.
- **`out of memory`** in DETAILS means that the system killed a program for that reason while the command ran.
- **A `secrets` step** is [`bh run --vals`](run.md#secrets) reading secrets. DETAILS has how many came from
  each kind of store (`2 openbao`), or which variable failed and why. The command that got the secrets has no
  summary, as its output isn't shown. If it failed with [`--messages`](run.md#known-messages), DETAILS has the
  known messages that were in its output.
- **A JOB column** comes first when the records come from more than one CI job (a report passed
  between jobs as an artifact), as the job's name and pipeline number (`deploy #212`), or `local`.

`--format markdown` (`-o markdown`) prints a heading that says whether everything passed, and the
table with a mark for each outcome: ✅ ok, 🟡 changes, ❌ failed, couldn't start or didn't finish. Pipe it into
[`bh github summary`](github.md) for the job's summary page, or `bh github comment` for the pull
request.

### In a pipeline

Name the report once for the job, and summarise it in a last step that runs even when an earlier
one failed or the job was cancelled. Every step's record is written as it starts and again as it ends, so the summary
shows the failed step too, and one that was killed:

```yaml
env:
  BH_REPORT: bh-report.json
steps:
  - run: bh tf fmt-check
  - run: bh tf test-all modules
  - run: bh run -- kubectl rollout status deploy/api -n prod
  - if: always()
    run: bh report summary --format markdown | bh github summary
```

On GitLab, put the summary in the job's `after_script`, which runs even when the script failed.

### Exit codes

`0` when the report was read, whatever its commands' outcomes: the steps that ran them have
already failed the job, and a summary isn't a gate. `1` when the report is missing or isn't a bh
report, so a misspelled `BH_REPORT` shows up. `2` for bad usage, such as no FILE and no
`BH_REPORT`.
