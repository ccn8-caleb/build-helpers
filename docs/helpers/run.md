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
bh run --vals env.yaml -- ./migrate.sh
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

**Every line the command writes is kept.** When stdout and stderr go to the same place, as in a CI log, they're
also in the order they were written. Elsewhere than on GitHub, a pass's output is left out, as above. Use `-v` to
have it.

**Long runs are shown live.** In CI, bh holds a command's output until it ends, to keep a quick one to a single line.
Once it has run for 30 seconds or written 1 MB, bh shows what there is, and the rest as it comes:

```text
==> terraform apply: still running, so here is its output as it comes
...terraform's output, up to now and from now on...
==> terraform apply: ok in 2m05s (3 added, 0 changed, 0 destroyed)
```

So if the job dies, the log has the output up to that moment. **A "still running" line with no result line after it
means that bh was killed.** `-q` turns this off, and then everything bh holds is lost if it's killed.

A command ended by a signal says which one: `==> make: FAILED (exit 143, SIGTERM) in 30.0s`. If the job ran out of
memory, bh says that too, where Linux counts it (in version 2 of its control groups):

```text
==> terraform plan: FAILED (exit 137, SIGKILL) in 48.0s
    the job ran out of memory: the system killed a program while this ran
```

That program is usually the command, or one that it started, and bh itself goes on. Something else in the same
container could also be the one that was killed.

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
as in a shell. If bh itself is [stopped](#stopping-a-command), it exits `1`. If the command passed but its record couldn't be written to the report, bh says why
and exits `1`.

`terraform plan -detailed-exitcode` (and tofu's) exits `2` when the plan has changes and `1` when it
fails. bh counts the `2` as a pass with changes, not a failure: the status line says `changes`
instead of `ok`, the record's outcome is `changes`, and bh exits `2` too, so a pipeline can still
branch on it:

```text
==> terraform plan: changes in 3.1s (1 to add, 0 to change, 0 to destroy)
```

## Stopping a command

A command that's killed halfway can do damage: terraform, for one, wouldn't save its state or release its lock.
So when you press Ctrl-C or a job is cancelled, bh tells the command to stop, and then **waits for as long as it
shows signs of life:**

```text
==> terraform apply: told to stop (the job was cancelled or timed out; got SIGTERM), and given time to do it safely
...what it wrote until now, and what it still writes...
==> terraform apply: FAILED (exit 1) in 42.0s
bh run: stopped: got SIGTERM
```

- **A sign of life is output.** If the command writes nothing for a minute, bh takes it to be stuck and ends it,
  together with what it started. Every line gives it another minute. terraform writes one every 10 seconds while
  it waits for a change to finish.
- **`--grace 5m` changes the minute.** Use it for a command that can be busy for longer without saying so.
- **The output is shown from then on,** also in CI, in case the job is ended before the command is. With
  [`--vals`](#secrets) it still isn't shown, but it does count as a sign of life.
- **With `--each`,** the directories that are left don't start.

**How the command is told** depends on what stopped bh:

| bh was stopped by | The command gets |
| --- | --- |
| Ctrl-C in a terminal | The terminal's own SIGINT. bh adds nothing, since terraform quits without saving at a second one |
| SIGINT elsewhere | SIGINT, and so does everything it started |
| SIGTERM, or [the end of the step's shell](#on-github) | SIGTERM, for the command alone, as its helpers (terraform's providers) have to outlive it. If it was a script, what it leaves running gets SIGINT, unless that ends within a second |
| SIGTERM in [a GitLab job](#on-gitlab) | GitLab's own SIGTERM. bh adds one only if the command still runs after 15 seconds |

More signals after the first change nothing.

**Your CI system has a limit of its own,** and nothing bh does can extend it. A `--grace` that's longer doesn't
help there. It's short for a `terraform apply`, so don't cancel one if you can help it. To see afterwards what
didn't get to its end, use [a report](#reports): a command that bh didn't see end is `unfinished` in it, and
[`bh report summary`](report.md#summary) in a last step that always runs shows that.

### On GitHub

GitHub sends the signals to the step's shell only, and [ends the step after about 10
seconds](https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-cancellation). The shell doesn't
pass them on. bh can hear of the cancel in two ways:

| The step has | bh hears of it | The command has |
| --- | --- | --- |
| `exec bh run …` as its last line | At once, as bh has taken the shell's place | 10 seconds, and is then killed |
| `bh run …` | After 7.5 seconds, when the shell is gone | Until the job's other steps are done. Its output is in the log for the first 5 seconds of that |

**Use `exec` unless the command needs longer than 10 seconds to stop.** Without it, the command goes on while the steps
with `if: always()` run, so a last step like that gives it more time:

```yaml
- run: bh run -- terraform apply -auto-approve tfplan
- if: cancelled()
  run: sleep 60        # time for the apply to stop
```

A program you put in the background with `&`, such as a server for later steps, isn't stopped when its step ends.

To keep a newer push from cancelling an apply, leave `cancel-in-progress` off in the workflow's `concurrency`.

### On GitLab

GitLab's runner hears of a cancel the next time it reports to GitLab, which can take a minute. In a job in a container
it then sends SIGTERM to every process, the innermost first, and ends the job about 20 seconds later. You don't need
`exec`. `after_script` still runs, in a container of its own, so keep the report in the project's directory.

**terraform's providers get that signal as well, even before terraform,** and bh can't prevent that.

> **What's been tested:** real cancels on GitHub's `ubuntu-24.04` and on GitLab 19.7 with the Docker executor. Jobs on
> other runners may get more or less time.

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

## Secrets

`--vals FILE` gives the command secrets from OpenBao, AWS, Azure and many other stores.
[`vals`](https://github.com/helmfile/vals) reads them, and bh runs the command with them, records that
they were read, and keeps them out of the log
([decision 006](../decisions/006-read-secrets-with-vals-in-bh-run.md)).

FILE is a `vals` file: a variable on each line, with a plain value or the address of a secret.

```yaml
DB_PASSWORD: ref+openbao://secret/shop/db#/password
DB_URL: postgres://app:ref+openbao://secret/shop/db#/password+@db:5432/shop
API_TOKEN: ref+awssecrets://shop/api#/token
LOG_LEVEL: info
```

```text
$ bh run --vals env.yaml -- ./migrate.sh
==> secrets: ok in 0.3s (1 awssecrets, 2 openbao)
bh run: the output of migrate.sh isn't shown, as it could hold a secret
==> migrate.sh: ok in 4.1s
```

The file holds addresses, not secrets, so it can be in your repository. Don't put a password or a
`secret_id` in an address, though `vals` accepts some there.

**Know these before you use it:**

- **The command's output is never shown,** whether it passes or fails. See [why, and how to work with
  it](#the-commands-output-isnt-shown).
- **Use `bh run --vals`, not `bh run -- vals exec`.** The second shows your secrets if the command prints
  them, and loses its exit code. See [the comparison](#why-not-vals-exec).
- **Weak secrets are refused,** such as `changeme` or a 5-digit PIN. See [the rule, and how to make an
  exception](#weak-secrets).
- **bh controls what bh shows.** It can't stop a command from putting a secret somewhere else. See
  [what's left to the command](#whats-left-to-the-command).
- **`vals` has to be installed** in the job, and [signs in to AWS and Azure in its own
  way](#signing-in), not through the `aws` and `az` commands bh uses elsewhere.

### What happens

1. bh has `vals` read every secret in the file, as a step called `secrets`. If one can't be read, is
   empty or is [too weak](#weak-secrets), **the command doesn't start** and bh exits `1`.
2. The variables are set for the command, and for nothing else: not for later steps of the job.
3. The command runs, and bh reports its exit code and how long it took.

With `--each`, the secrets are read once and every directory gets them. A variable that's already set is
replaced by the file's, and bh says which:

```text
bh run: already set, and replaced by env.yaml: LOG_LEVEL
```

### The command's output isn't shown

A command can print a secret in any form: as it is, in base64, escaped, backwards, or a letter at a time.
Nothing can recognise them all, so replacing secrets with `***` would always let some through. With
`--vals`, bh throws the command's output away instead. That goes for both of its
streams, in CI and on your own machine, and `-v` is refused.

What you still get is the status line, the exit code, the duration and the [record](#reports). There's no
[summary](#output), such as terraform's "1 to add", because it would come from the output.

**To work with that,** give `--vals` to the one step that needs the secrets, and keep that step small. With
terraform, for example, you can show the plan in a step of its own, **but only if every variable and output that
holds a secret is marked `sensitive`.** Otherwise `terraform show` prints it, and bh doesn't stop it, as that step
has no `--vals`:

```sh
bh run --vals env.yaml -- terraform plan -out tfplan    # needs the secrets, shows nothing
bh run -- terraform show tfplan                         # doesn't need them, shows the plan
```

A plan file can hold secrets too, so don't keep it as an artifact that others can read.

- **When the command fails,** have bh say [which known messages](#known-messages) were in its output. Use
  different exit codes for different failures in your own scripts, too.
- **To see the output,** run the command on your own machine, where nobody else can see it, with
  secrets for a test environment: `vals exec -i -f env.yaml -- ./migrate.sh`.
- **A command that asks a question** seems to hang, since you can't see the question. Use its option to
  answer beforehand.

### Known messages

`--messages FILE` tells you more about a failure without showing the output. FILE lists the messages to look for,
one on each line; lines that start with `#` are notes:

```text
# the steps of migrate.sh
step 1: create tables
step 2: backfill users
# what usually goes wrong
connection refused
already exists
```

```text
$ bh run --vals env.yaml --messages known.txt -- ./migrate.sh
...
==> migrate.sh: FAILED (exit 7) in 4.1s
    its output had "step 1: create tables", "step 2: backfill users", "connection refused"
```

Here it got as far as step 2, and then lost the database. Have your own scripts print a line for each step, and
put those lines in the list.

- **What's shown is your list's text,** never the output's. They're in the order they first appeared, each once.
- **A message has to match exactly,** capitals included, within one line of the list and at least 6 characters
  long.
- **Only a failure shows them.** If there were none, bh says `its output had none of the known messages`: the
  error is a new one, so look at the output on your own machine and add a line for it.
- **They're in the [report](#reports) too,** and in [`bh report summary`](report.md#summary).
- **A message that overlaps a secret is never reported,** even when it was there, because that could confirm a
  guess. bh doesn't say that it left one out. So if a message never shows, compare it with your secrets, and with
  very short ones especially: with a secret of `1`, `step 1` is never reported.

**Review changes to the list as you do your pipeline.** bh can't tell that a message is a guess at a secret in
another form, such as base64. If it's right, and the command prints it that way, bh reports it. Whoever could do
that already has the guess, and can change what your pipeline runs, which gives them the secrets anyway.

### When a secret can't be read

`vals`' own messages aren't shown either, because they can quote the start of a secret. bh says which
variable it was, from which kind of store, and why, in its own words:

```text
==> secrets: FAILED in 0.1s
    DB_PASSWORD (openbao): the store doesn't have it, or not under that key
bh run: can't use the secrets in env.yaml, so migrate.sh didn't start
```

| bh says | What to check |
| --- | --- |
| `the store doesn't have it, or not under that key` | The path and the `#/key` at the end |
| `the secret has no keys to take one from` | It's plain text, not JSON: leave out the `#/key` |
| `permission denied` | That the job may [read this secret](#signing-in). On AWS, also that `AWS_REGION` is the secret's region: with rights to that secret only, a wrong region gives this too |
| `permission denied to the KMS key the secret is encrypted with` | That the job has `kms:Decrypt` on that key |
| `the sign-in has expired, or isn't valid`, `the job isn't signed in to the store` | The job's [sign-in](#signing-in) |
| `no AWS region is set` | Set `AWS_REGION` to the secret's region |
| `the AWS profile doesn't exist` | The name in `AWS_PROFILE` |
| `couldn't reach the store` | The address, such as `BAO_ADDR`, and the network |
| `vals doesn't know a store called "…"` | The spelling of the store's name. On its own, `vals` would pass the address on as the value |
| `the secret is empty` | The store has it, with nothing in it |
| `below the minimum for a secret` | It's [too weak](#weak-secrets): replace it, or allow it by name |
| `there's no secret called "…" to allow as weak` | The name after `--allow-weak`: it has to be a variable in the file whose value is from a store |
| `vals failed for a reason bh doesn't know` | Run the command it gives you, where nobody else can see the output |

### Weak secrets

A short or common password can be guessed, however well it's hidden. So bh refuses a secret that's clearly too
weak, and the command doesn't start:

```text
==> secrets: FAILED in 0.3s
    below the minimum for a secret: DB_PASSWORD; what that is: https://build-docs.concatn8.com/helpers/run/#weak-secrets
bh run: can't use the secrets in env.yaml, so migrate.sh didn't start
```

A secret needs **at least 12 characters, and at least 8 when the parts that are easy to guess count as one**:

| Part | Counts as | Example |
| --- | --- | --- |
| A common word: `password`, `admin`, `changeme`, `test`, `postgres`, `qwerty` and the like, also written as `p@ssw0rd` | 1 | `password1234` is 2 |
| Three or more letters or digits in order, up or down, or three or more of the same character | 1 | `123456789012` is 2 |
| A secret that is one part over and over | That part, once | `x7Gq!x7Gq!x7Gq!` is 5 |
| Any other character | 1 | `q8VzTm3kYw6r` is 12 |

Capitals make no difference, and spaces around a secret don't count. Secrets made by a generator pass.

**To fix one,** make a random secret and put it in the store: `openssl rand -base64 32` prints one. Do that for test
and development environments too. Their passwords tend to be reused, and their servers are often easier to reach.

**When a secret has to be short,** such as a PIN, allow it by the name of its variable. Repeat the flag for more:

```sh
bh run --vals env.yaml --allow-weak DOOR_PIN -- ./migrate.sh
```

There's no flag that allows all of them, so a new weak secret is still found. Anyone who can read your pipeline can
see that this one is weak, so make sure that something else protects it, such as a limit on wrong guesses.

- **Only secrets are checked:** what comes from a store. A user name or a setting in a store is checked as well,
  since bh can't tell it from a secret. Put it in the file as a plain value instead: `DB_USER: app`.
- **A secret within a longer value is checked by itself.** In `postgres://app:ref+…+@db`, that's the password. If
  a variable has several, `--allow-weak` covers them all. But if the store has the whole URL as one secret, bh
  can't tell which part is the password, and checks the URL.
- **The error doesn't say what's wrong with a secret,** because that would help someone guess it. Compare it with
  the table yourself.
- **A secret that passes isn't always strong.** bh finds the plainly weak ones. It can't tell that a password is
  your company's name and the year, was used elsewhere, or has leaked.

### What's left to the command

bh keeps secrets out of everything it shows: the log, its errors and the report. On GitHub it also takes
away the files through which a step can show something (`GITHUB_STEP_SUMMARY`, `GITHUB_OUTPUT`, `GITHUB_ENV`
and `GITHUB_STATE`), so a command that uses one fails. But the command has the secrets, and what it does with
them is up to it:

- **Files it writes.** A later step that prints or uploads one would show what's in it.
- **Anything it sends elsewhere:** a request, a comment on a pull request, or a log kept by a service.
- **Its environment,** which other processes of the same user on that machine can read while it runs.

So only give secrets to a command you trust with them.

### Why not `vals exec`?

`vals` can run a command itself, so this also works, with the same file:

```sh
bh run -- vals exec -i -f env.yaml -- ./migrate.sh
```

But bh then only sees `vals`. As of `vals` 0.54.0:

| | `bh run --vals env.yaml -- CMD` | `bh run -- vals exec -i -f env.yaml -- CMD` |
| --- | --- | --- |
| Secrets the command prints | Never shown | **Shown** |
| Secrets in `vals`' errors | Never shown | **Can show the start of one** |
| Exit code | The command's own | **`1` for every failure,** so `terraform plan -detailed-exitcode`'s "changes" looks like an error |
| Status line and record | Named after the command | Named `vals exec` |
| A missing secret | Names the variable and the reason | `unexpected type of value: <nil>(<nil>)` |
| An empty secret | The command doesn't start | The command runs without it |
| bh's own environment | Always passed on | Only with `-i` |

### Installing `vals`

Pin the version and check what you download:

```sh
V=0.54.0
curl -fsSLO https://github.com/helmfile/vals/releases/download/v$V/vals_${V}_linux_amd64.tar.gz
curl -fsSL https://github.com/helmfile/vals/releases/download/v$V/vals_${V}_checksums.txt |
  grep "vals_${V}_linux_amd64.tar.gz" | sha256sum -c -
mkdir -p ~/.local/bin && tar -xzf vals_${V}_linux_amd64.tar.gz -C ~/.local/bin vals
```

`~/.local/bin` has to be on the `PATH`. On GitHub: `echo "$HOME/.local/bin" >> "$GITHUB_PATH"`.

### Signing in

bh signs in to nothing. `vals` does, from the job's environment:

| Store | Address | `vals` signs in with | The least the job needs |
| --- | --- | --- | --- |
| OpenBao | `ref+openbao://MOUNT/PATH#/KEY` | `BAO_ADDR`, and `BAO_TOKEN` or `BAO_TOKEN_FILE` | `read` on `MOUNT/data/PATH` |
| AWS Secrets Manager | `ref+awssecrets://NAME`, `#/KEY` for a key of a JSON secret | The usual `AWS_…` variables or profile, and `AWS_REGION` | `secretsmanager:GetSecretValue` on the secret |
| AWS Parameter Store | `ref+awsssm://PATH`, without the first `/` | The same | `ssm:GetParameter` on the parameter |
| Azure Key Vault | `ref+azurekeyvault://VAULT/NAME` | The usual `AZURE_…` variables, or `az login` | `Key Vault Secrets User` on the vault or the secret |

- **An AWS secret encrypted with your own KMS key** also needs `kms:Decrypt` on that key.
- **With more than one sign-in in a job,** `vals` may pick another than `aws` or `az` would. For Azure,
  `AZKV_AUTH=cli` makes it use `az login`'s.
- **A role you've just given on a Key Vault** can take a few minutes to work. Until then, bh says `permission denied`.
- **Every other store,** and every option of an address, is in
  [`vals`' documentation](https://github.com/helmfile/vals#supported-backends).

> **What's been tested:** on 2027-01-01, with `vals` 0.54.0: OpenBao 2.7.3, and both AWS stores and Key Vault in
> real accounts. Each permission in the table was enough on its own, with `kms:Decrypt` added for secrets encrypted
> with our own KMS key. AWS was signed in with a profile and with a role's `AWS_…` variables. Azure was signed in with
> `az login`, a client secret, a certificate, and GitHub's token as below.

**To read a Key Vault from GitHub without a stored password,** let an app in Microsoft Entra ID trust your
repository (a *federated credential*), and give it `Key Vault Secrets User`. Then hand `vals` GitHub's own token:

```yaml
permissions:
  contents: read
  id-token: write # lets the job ask GitHub for a token
steps:
  # ... install bh and vals
  - env:
      AZURE_TENANT_ID: ${{ vars.AZURE_TENANT_ID }}
      AZURE_CLIENT_ID: ${{ vars.AZURE_CLIENT_ID }}
      AZURE_FEDERATED_TOKEN_FILE: ${{ runner.temp }}/azure-token
    run: |
      curl -fsS -H "Authorization: bearer $ACTIONS_ID_TOKEN_REQUEST_TOKEN" \
        "$ACTIONS_ID_TOKEN_REQUEST_URL&audience=api://AzureADTokenExchange" |
        jq -r .value > "$AZURE_FEDERATED_TOKEN_FILE"
      bh run --vals env.yaml -- ./migrate.sh
```

- **The subject that the app trusts has to match the token's exactly.** Newer repositories have numbers in it, as in
  `repo:OWNER@123/REPO@456:ref:refs/heads/main`. `gh api repos/OWNER/REPO/actions/oidc/customization/sub` shows yours.
- **The token only lasts a few minutes,** so get it in the step that uses it.

**This is for secrets a pipeline step needs.** A running app should read its own from the store, with its
own identity: ECS, Container Apps and Kubernetes (with external-secrets) can all do that, and then the
pipeline never has them.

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
| `exit_code`, `outcome` | The command's exit code; `ok`, `changes` (see [Exit codes](#exit-codes)), `failed` (any other non-zero exit), `error` (it couldn't start; `error` then says why) or `unfinished` (see below) |
| `signal` | The signal that ended the command, such as `SIGTERM`; missing when none did |
| `out_of_memory` | `true` when the command failed and the system killed a program for lack of memory while it ran; missing otherwise |
| `summary` | The counts from the table under [Output](#output), when bh recognised them. For a `secrets` step, how many variables came from each kind of store |
| `messages` | Only for a command that failed with [`--messages`](#known-messages): the known messages its output had |
| `secrets` | Only for a [`--vals`](#secrets) `secrets` step: the names of the `variables` it read, and `vals_version`. Never a value or an address |
| `bh_version`, `bh_build` | The bh that wrote the record, and the commit it was built from (`-modified` when built with uncommitted changes), or its release tag when that's all it knows |
| `ci` | The platform, pipeline number, job, commit, branch or tag, and the run's URL; missing outside CI |

**A record is there from the moment the command starts,** with the outcome `unfinished` and the exit code `-1`, and
gets the rest when it ends. One that's still `unfinished` when the job is over is of a command that bh didn't see end,
because bh was killed. If you check reports yourself, count an `unfinished` as a failure.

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
| `vals` | `-f`, `-o` |

`kubectl -n prod rollout status deploy/api` records `kubectl -n=prod rollout status deploy/api`;
`terraform plan -var token=s3cret` records `terraform plan -var`, with one omitted argument. Output
isn't recorded either; the tool's own files and pipes carry it, as they did before.

[`bh report summary`](report.md#summary) prints a report as a table, or as markdown for the job
summary. Read reports with `jq` for anything else:

```sh
jq -r '.records[] | select(.outcome != "ok" and .outcome != "changes") | "\(.dir): \(.name) exit \(.exit_code)"' bh-report.json
jq '[.records[].duration_ms] | add / 1000' bh-report.json   # seconds spent
```

Two bh processes appending to the same report at the same moment can lose one record; give
parallel jobs their own reports.
