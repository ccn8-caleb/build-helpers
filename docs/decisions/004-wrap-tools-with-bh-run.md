# 004 Wrap tools with `bh run -- <command>`, and keep bh's own commands for orchestration

## Status

Decided (2026-12-10). The runner and its reports are [`bh run`](../helpers/run.md), and
`tf fmt-check`, `validate-all` and `test-all` run on it, and `bh report summary` reads its reports;
`bh report merge`, `--from-report` and deploy records are still to come.

## Context

bh wraps other tools: terraform, kubectl, kubeconform, docker, and the aws and az CLIs. Two
principles for how it should wrap them were stated on 2026-12-09:

- **Knowing the tool is enough.** If you know how the terraform CLI works, you already know how
  bh's terraform commands work. bh shouldn't hide the tools behind a vocabulary of its own.
- **Wrapping should add something.** Wrapping a tool should make it measurable, and help the tools
  work together, not only shorten a command line.

A review of bh 0.1.17 against both principles found:

- **Most flags already match the tools:** `--context`, `-n/--namespace`, `--timeout` and
  `--replicas` (kubectl); `--kubernetes-version` and `--schema-location` (kubeconform); `-g`,
  `-i/--image` and `--min-replicas` (az); `--cluster`, `--service` and `--region` (aws);
  `-u/--username` and `--password-stdin` (docker).
- **Some are bh's own names:** `bh aca -a/--app` (az `-n/--name`), `--group` (az
  `--resource-group`), `--container` (az `--container-name`), `bh ecs scale --count` (aws
  `--desired-count`), `bh k8s deploy -d/--deployment` (kubectl `deployment/NAME`),
  `bh tf plan-summary -C/--dir` (terraform `-chdir`), and no `--kubeconfig` on the `bh k8s`
  commands.
- **No way to reach the tool's other flags.** `bh tf validate-all`, `test-all` and `fmt-check` run
  fixed terraform command lines, and `bh k8s validate` a fixed kubeconform one. Nothing like
  terraform's `-filter`, `-var`, `-verbose` or `-parallelism` can be added.
- **Output written only for people.** Steps print `==> dir: ok (3 passed)` lines, folded into
  groups on GitHub. They carry no durations, and there's no machine-readable record of what ran,
  how long it took and how it ended. Deploy results (revision, previous image, failure reason, time
  to detect a failure) are only in log text.
- **One working chain between tools:** `terraform show -json` → `bh tf plan-summary` →
  `bh github comment`. Other hand-offs, such as turning terraform outputs into the variables
  `bh release` reads, are written by hand in each pipeline.

A first idea was to pass extra arguments through after `--` on each command
(`bh tf test-all modules -- -filter=…`). It reads oddly: the tool's flags end up behind a bh
command, and every command would need it separately.

### How other tools wrap CLIs

Checked on 2026-12-10:

- **Prefix runners: the wrapper's options, `--`, then the tool's command unchanged.**
  `aws-vault exec prod -- terraform plan` and `op run -- …` add credentials.
  [`datadog-ci trace --name build -- make build`](https://docs.datadoghq.com/continuous_integration/pipelines/custom_commands/)
  records a command as a timed span in CI. `gotestsum --junitfile out.xml -- -race ./...` adds
  output formats and a JUnit report to `go test` without hiding any of its flags.
  [`terramate run --changed -- terraform plan`](https://terramate.io/docs/reference/cmdline/run)
  runs a command in every stack that changed. Here `--` means "the rest is a complete command",
  and the user types the tool's command as they always would.
- **Mirroring the tool's commands.** `terragrunt plan -out x` takes terraform's own commands and
  flags. After years of passing unknown commands through to terraform, Terragrunt's
  [CLI redesign](https://terragrunt.gruntwork.io/docs/migrate/cli-redesign) kept shortcuts only
  for common commands, requires `terragrunt run -- <command>` for the rest, stopped forwarding
  unknown commands in v0.88, turned `run-all` into `run --all`, and dropped the `--terragrunt-`
  prefix from its own flags. Clashes between the wrapper's names and the tool's were the reason.
- **Invisible shims** (tfenv, tenv, asdf, mise) put their own `terraform` on `PATH`. Nothing to
  learn, but nothing visible to add either.
- **Plugins inside the tool** (kubectl plugins, `docker buildx`, `gh` extensions) keep the tool in
  front and add verbs to it. Only tools with a plugin mechanism allow it; terraform, az and aws
  don't.
- **A vocabulary of its own** (Atmos components, Helmfile, Pulumi): powerful, but everything is
  relearned.

## Criteria

- Nothing to relearn: a wrapped command is typed the way the tool documents it.
- Nothing lost: what bh's commands do today keeps working.
- Measurable: every wrapped command has a duration, an outcome and an exit code, available as data
  as well as log lines.
- No name clashes between bh's options and any tool's, now or when a tool adds flags.
- The same in GitLab CI/CD, GitHub Actions and a terminal.
- Compatible: existing command lines, flags and environment variables keep working.

## Options

**A. Pass-through after `--` on each bh command** (`bh tf test-all modules -- -filter=…`). Small
to build, but the tool's flags sit behind a bh command, only the commands that implement it get
it, and each one documents it separately.

**B. Mirror the tools' command trees** (`bh terraform test -filter=…`), Terragrunt's shortcut
style. Short to type, but `bh terraform` is already a group of bh's own commands, so every word
needs a rule for whether bh or terraform owns it. Terragrunt moved away from forwarding unknown
commands for exactly that reason.

**C. One runner, `bh run [options] -- <command>`, plus bh's own commands only for orchestration
(chosen).** The command after `--` is the tool's, unchanged. bh's options always come before `--`,
so they can't clash with any tool's flags.

**D. Shims on `PATH`.** Invisible, so there's nothing to relearn, but nothing to add either:
reports, waits and summaries need a visible command.

## Decision

Option C.

### The runner

```sh
bh run -- terraform test -filter=tests/eks.tftest.hcl -verbose
bh run --each 'modules/*/*' --report run.json -- terraform test
bh run -- kubectl rollout status deploy/api -n prod
```

- **Everything after `--` runs unchanged**, with the same arguments, environment, stdin and exit
  code. `--` is required, so nothing a tool accepts can be mistaken for a bh option.
- **Any command, not only the tools bh knows.** A new tool can be run, timed and reported the day
  it's needed, without a bh release. Knowing a tool only adds extras on top (below).
- **bh's options come before `--`:**
  - `--each PATTERN…` runs the command in each matching directory (Terragrunt's `run --all`,
    Terramate's stacks). It runs all of them even when one fails. Each directory gets its own step
    line and report record, with its outcome, exit code and duration. bh then exits `1` if any
    directory failed and `0` if none did, because directories can fail with different codes and
    no single one of them stands for the whole run. Without `--each`, the command's own code
    passes through.
  - `--report FILE` writes a JSON report of the run (below).
  - `-C/--chdir DIR` runs it in another directory (terraform's own flag name).
  - `--name` sets the step name in logs and reports.

  Each also reads an environment variable (`BH_REPORT`, …), so a pipeline sets it once.
- **Output:** on a terminal, the command's output streams as it always does, prompts included
  (`terraform apply`, `kubectl exec -it`). In CI, each run is one step: a line with its outcome and
  duration (`==> terraform test: ok in 4.2s`), with the output folded into a group on GitHub, or
  shown in full when it fails. `--quiet` and `-v` choose otherwise, as the `bh tf` commands do
  today.
- **The report** is a JSON document with a `schema` version and a list of records, one per
  command run (one per directory with `--each`). If the file already exists, bh adds its records
  to the list, so several steps of a job can share one report. A record holds whatever is relevant
  about the run: start time, duration, exit code, outcome, directory, the command's words and flag
  names, bh's version, and the CI context bh already reads (platform, pipeline, job, commit, ref), plus
  a tool's summary when bh recognises one. Flag values are left out, because they can carry
  secrets (`-var`, tokens).

  ```json
  {
    "schema": 1,
    "records": [
      {
        "name": "terraform test",
        "command": ["terraform", "test", "-filter", "-verbose"],
        "dir": "modules/aws/eks",
        "started": "2026-12-10T09:14:02Z",
        "duration_ms": 4210,
        "exit_code": 0,
        "outcome": "ok",
        "summary": {"passed": 3, "failed": 0},
        "bh_version": "0.1.18",
        "ci": {"platform": "github", "pipeline": "812", "job": "test", "commit": "1a2b3c4d", "ref": "development"}
      }
    ]
  }
  ```
- **Known tools get automation defaults through the environment, never by changing the command.**
  For terraform in CI that's `TF_IN_AUTOMATION=1` and `TF_INPUT=0`. When a tool's own summary is
  recognisable (terraform test's "3 passed, 0 failed"), it's added to the step line and the record.
  When it isn't (with `-json`, say), bh reports only what every command has: duration and exit
  code.

### bh's own commands

- **bh keeps a command of its own only where no single tool command does the job:**
  - several calls with decisions between them: `ecs`, `aca` and `k8s deploy`, `release`, waits
    with `--fail-fast`;
  - reading tool output into a verdict: `tf plan-summary`, `tf coverage`, `k8s image-lint`;
  - hand-offs between tools: `github comment`, and outputs-to-variables when it comes.

  If a tool command plus `bh run` options does the job, it doesn't get a bh command.
- **Their flags take the tool's names where the meaning is the same**, for new commands from now
  on. bh's own names are for bh's own ideas (`--canary-count`, `--fail-fast`, `--mode`).
- **They report the same way as `bh run`:** the same step lines with durations, and records in
  the same `--report` document, holding whatever is relevant about what they did. For a deploy
  that's the target, the image and the previous image, the revision or task definition, the
  outcome and failure reason, and when the failure was detected. Each command's fields are
  designed with that command, under the same `schema` version.

### Chaining

The report is also how bh's steps hand results to each other: a record of the run that later steps
read, across steps and across jobs.

- **One report per job, set once.** `BH_REPORT` names the file and every bh step adds its records
  to it. A failed step still stops the job, but its record is already written. So a last step
  that always runs (`if: always()` on GitHub, `when: always` on GitLab) can report on every step
  before it.

  ```yaml
  env:
    BH_REPORT: bh-report.json
  steps:
    - run: bh tf fmt-check
    - run: bh run --each 'modules/*/*' -- terraform test
    - run: bh release deploy
    - if: always()
      run: bh report summary | bh github summary
  ```

- **Later steps read earlier results.** The report is plain JSON, so `jq` reads it with nothing
  from bh (`jq -r '.records[] | select(.deploy) | .deploy.image' bh-report.json`). bh doesn't add
  a query language of its own, for the same reason it doesn't hide the tools it wraps. Commands
  that act on an earlier step's result take `--from-report`: a `bh release rollback` would
  redeploy a failed deploy's `previous_image`, and `bh release cleanup` would know whether the
  canary was scaled up. Neither has to be worked out again or passed in a file of its own.
- **Across jobs,** the report travels as a CI artifact and later jobs keep adding to it, so a
  deploy job's report also holds the records of the tests that gated it. Because records from
  different jobs can share a file, the CI context (platform, pipeline, job, commit, ref) and bh's
  version are in every record, not once per document.
- **bh's report commands do what jq doesn't do well:**
  - `bh report summary` renders the records as a table of steps, outcomes and durations, as text
    or markdown, to pipe into `bh github summary` or `bh github comment`;
  - `bh report merge` combines the reports of parallel jobs (a matrix across clouds, say) into
    one.

  Gates on report data (a deploy that took too long to detect a failure, say) wait until there's
  a need for them.
- **Pipes still carry data.** `bh run -- terraform show -json tfplan | bh tf plan-summary --json -`
  stays a pipe. The report holds facts about each run, not the tools' own output, which has its
  own files and streams.

### Compatibility

- Every current command, flag, short form and environment variable stays as it is. The flags
  whose names differ from the tool's (`--app`, `--group`, `--count`, …) aren't renamed, and the
  tools' names aren't added as aliases for now. That can be its own decision later.
- `bh tf validate-all`, `test-all` and `fmt-check` stay as shortcuts. Underneath they become
  `bh run --each` with a fixed terraform command line (plus `init` first, for `validate`), so they
  gain durations and reports without changing what they print or how they exit.

## Consequences

- Better: any command of any wrapped tool can be run, measured and repeated across directories
  without bh having a command for it, and without learning anything beyond `bh run`. Reports give
  pipelines durations and outcomes to chart (deploy frequency, change failure rate, time to detect
  a failure) without parsing logs.
- Worse: `bh run -- terraform test` is longer than `terraform test`; the gain is only there when a
  run option or the report is wanted. Two ways to do some things exist side by side
  (`bh tf test-all` and `bh run --each … -- terraform test`), so the docs must say the first is a
  shortcut for the second.
- `bh run` passes a command's exit code through unchanged, while bh's own commands turn any
  failure into exit `1`. Tools that use other codes need the first (`terraform plan
  -detailed-exitcode` returns `2` for "changes present"). With `--each` the run exits `1` on any
  failure, and each directory's own code is in its step line and report record.
- New commands must justify themselves: the review question for a new bh command is "why isn't
  this `bh run` plus an option?".
- **Revisit if:** users keep typing the same `bh run -- <tool> <subcommand>` lines, so that
  Terragrunt-style shortcuts (`bh terraform test`) earn their keep; or a tool gains a plugin
  mechanism that would let bh's additions live inside it.

## Input

The maintainer set the direction in the review of 2026-12-09 and 2026-12-10:

- "Anything the build-helpers tool wraps … should be done to allow for better metrics, and enable
  better collaborative work between the tools it wraps."
- "If at all possible, tooling should not be abstracted from how the wrapped tools work but retain
  the flags those tools normally use so if you know how terraform CLI works for example, you
  already know how the bh wrapped one works as well."
- Asked how similar tools do it, without sacrificing functionality or making bh a matter of
  relearning the wrapped tools.
- Chose `bh run --` over mirroring the tools' commands, and to keep the current flag names and
  aliases as they are for now.
- Asked for a way to chain bh commands through the reporting, and for it to be written into this
  record (2026-12-10).
- Settled the draft's open questions on 2026-12-10:
  - **Any command:** "any command allows for expanding bh's capability footprint without making
    updates".
  - **`--each`:** "bh should return an exit code indicating failure and also be able to tell each
    directory's results".
  - **Report format:** JSON.
  - **Deploy commands:** "JSON format records with any relevant data about the executed command".
