# 006 Read a command's secrets with `vals`, and run, hide and record it with `bh run`

## Status

Decided (2027-01-01). How it works in use: [Secrets](../helpers/run.md#secrets).

(Number 005 is taken by the draft on reading reference data, on its own branch.)

## Context

Pipelines need secrets: a database password for a migration, a token for an API. bh has no way to read
one from a store. Its only code for a secret store is `baoenv`, a tool for this repository's own
real-cloud tests, and it works with OpenBao alone.

OpenBao is the self-hosted way to keep secrets. The owner wants bh's tooling to serve the clouds' own
stores as well: AWS Secrets Manager, AWS Systems Manager Parameter Store and Azure Key Vault.

Three things are easy to mix up here, and only the first is this decision:

- **A secret a pipeline step needs.** This record.
- **A secret a running app needs.** ECS, Container Apps and Kubernetes can read it from a store
  themselves, with the app's own identity. Passing it through a pipeline would give the pipeline access
  it doesn't need.
- **Credentials for a cloud itself.** A pipeline signs in through OIDC, and a local test run uses your own
  sign-in or [OpenBao's](003-short-lived-local-cloud-credentials-from-openbao.md).

[`vals`](https://github.com/helmfile/vals) already reads secrets from all of these stores, and many
more. It's open source and actively maintained. Its file maps variables to addresses:

```yaml
DB_PASSWORD: ref+openbao://secret/shop/db#/password
API_TOKEN: ref+awssecrets://shop/api#/token
LOG_LEVEL: info
```

[Decision 004](004-wrap-tools-with-bh-run.md) says how bh treats such a tool: you use it the way its own
documentation says, and bh adds what makes it measurable.

### What `vals` does on its own under `bh run`

Tried on 2027-01-01 with `vals` 0.54.0 and OpenBao 2.7.3, as
`bh run -- vals exec -i -f env.yaml -- COMMAND`. It works today, with these gaps:

- **The command's exit code is lost.** Any failure becomes 1. `terraform plan -detailed-exitcode`, where 2
  means "there are changes", looks like an error.
- **Values aren't hidden.** A command that printed the password put it in the log.
- **The log and the report are about `vals`,** not the command: the step is called `vals exec`, and bh
  doesn't add what it knows about terraform.
- **A missing secret is hard to find.** The error was `unexpected type of value: <nil>(<nil>)`.
- **An empty secret passes,** and the command runs with an empty variable.
- **Its own errors can show part of a secret.** Asked for a key of a secret that is plain text, it quoted the
  first 7 characters.
- **A misspelled store isn't an error.** With `ref+nosuch://x`, the variable's value is that text.

`vals eval -f env.yaml -o json`, which only reads the values, leaves the running to bh: it prints them
as JSON, and says clearly which one is missing. The last three are for bh to deal with.

## Criteria

- **Nothing to relearn:** the file and the addresses are the ones `vals` documents.
- **The same for every store:** moving a secret changes its address and nothing else.
- **No leaks, without exception:** bh never shows a secret, in any form. It's never in an argument, a file, a
  log, an error or a report.
- **Measurable:** the log and the report say that secrets were read, how long it took and how it ended.
- **Fails loudly:** a secret that can't be read, or is empty, stops the command before it starts.
- **Little for bh to maintain.**

## Options

**A. Only document `bh run -- vals exec …`.** Nothing to build, but the gaps above stay.

**B. `bh run --vals FILE`, which reads the values with `vals eval` and runs the command itself
(recommended).** `vals` does all the reading. bh runs the command, times and records it, and keeps the
secrets from being shown.

**C. Build `vals` into bh as a Go library.** No program to install, but its `go.mod` lists some 280
modules, for bh to keep current. bh calls every other tool as a program.

**D. Read the stores in bh, through `aws`, `az` and `bao`.** The first draft of this record. It rebuilds
what `vals` already does, for fewer stores.

## Decision

Option B.

```sh
bh run --vals env.yaml -- ./migrate.sh
bh run --vals env.yaml --report bh-report.json -- terraform plan -detailed-exitcode
```

### What each does

| `vals` | bh |
| --- | --- |
| The file and its addresses | Runs `vals eval` on it, and stops if that fails |
| Signing in to each store | Gives the values to the command, in its environment only |
| Reading the values | Shows none of the command's output, or of `vals`', and keeps the exit code |
| Which stores exist | Times and records the read, like any other step |

### Logging and monitoring

- **Reading the secrets is a step of its own:** `==> secrets: ok in 0.3s (2 openbao, 1
  awssecrets)`. A store that is slow or down then shows up as that, not as a slow migration.
- **The report gets a record for it:** how long it took, how it ended, the version of `vals`, which kinds
  of store were read, and the names of the variables. It never has a value. It doesn't have addresses
  either, because `vals` accepts credentials in them (`secret_id=`).
- **The command's own step and record** have its name, exit code and duration, as without `--vals`. There's no
  summary, since that comes from the output.
- `bh report summary` shows both, with no change.

### Behaviour

- **The command's output isn't shown,** passed or failed, in CI or on a terminal. bh throws it
  away. All it notes is that something came, to know that a command it told to stop is still at work.
  - The first version replaced each secret with `***`. That can't be complete: a command can encode, reverse,
    split or encrypt a secret, and no filter knows every form. The owner ruled that out: "All secrets must be
    hidden". Not showing the output is the only way to be sure.
  - There's no option to show it. Adding one would be a decision of its own.
- **`--messages FILE` says what went wrong in words known beforehand.** When the command fails, bh gives the
  messages from that list that were in its output: the list's text, never the output's.
  - A message that overlaps a secret is never reported, and bh doesn't say so, because either answer would
    confirm a guess.
  - Messages have at least 6 characters, so that a list of letters can't spell out a secret.
- **`vals`' messages aren't shown.** bh gives the variable, the kind of store and the reason in its own words.
- **On GitHub,** the command doesn't get the files that can show something on the run's page or in later steps'
  logs (`GITHUB_STEP_SUMMARY`, `GITHUB_OUTPUT`, `GITHUB_ENV`, `GITHUB_STATE`).
- **An address that `vals` left as it was is an error,** so a misspelled store can't become a password.
- **All of them are read first.** If one fails or is empty, the command doesn't start.
- **A secret that's clearly too weak is refused,** in every environment: one with fewer than 12 characters, or fewer
  than 8 when common words, runs such as `1234` and repeats count as one. Random secrets pass.
  - `--allow-weak NAME` makes an exception for one variable. Nothing allows all of them at once.
  - bh names the variable, but not which part of the rule it fails, since that would help someone guess it.
  - It isn't a measure of strength. That a secret was reused or has leaked can't be seen from its characters, and
    asking a service about it would send part of its hash elsewhere.
- **With `--each`,** they're read once and used in every directory.
- **The file wins** over a variable that is already set, as in `vals exec`. bh says so, by name.
- **If `vals` isn't installed,** the error says so and links to its installation page.
- **bh signs in to nothing** and stores nothing.

### Signing in, and the least a job needs

| Store | `vals` signs in with | The job needs |
| --- | --- | --- |
| OpenBao | `BAO_ADDR`, and `BAO_TOKEN` or a token file | `read` on `<mount>/data/<path>` |
| Secrets Manager | The usual AWS variables or profile | `secretsmanager:GetSecretValue` on the secret |
| Parameter Store | The same | `ssm:GetParameter` on the parameter |
| Key Vault | The usual Azure variables, or `az login` | `Key Vault Secrets User` on the vault or the secret |

With your own KMS key, AWS also needs `kms:Decrypt` on it. The OpenBao and AWS rows were checked against the
calls `vals` really makes (AWS with a stand-in). Key Vault's is from the documentation.

*2027-01-01, later:* the AWS and Key Vault rows were checked in real accounts, and each permission was
enough. That includes `kms:Decrypt` for a key of our own.

### Which store to choose

bh has no default. The guide compares them:

| | Cost | Choose it when |
| --- | --- | --- |
| OpenBao | No charge per secret. You run, back up and update the server | You host things yourself, or use several clouds |
| Parameter Store | Standard parameters are free, up to 4 KB each | You're on AWS and don't need rotation built in |
| Secrets Manager | $0.40 a secret a month, and $0.05 per 10,000 calls | You're on AWS and want it to rotate secrets |
| Key Vault | By the operation, about $0.03 per 10,000 **[guess: from older Microsoft Q&A answers]** | You're on Azure |

Prices were looked up on 2027-01-01, and are checked again on the price pages when the guide is written.

*2027-01-01, later:* [the guide](../guides/secrets.md) is written. AWS's and Azure's price lists confirm these prices,
including Key Vault's.

## Consequences

- **Better:** one way to use a secret in a pipeline, whichever store it's in and on any platform, with no
  store-specific code in bh. A new store in `vals` works the day it's released.
- **Worse:**
  - Jobs that use `--vals` have to install `vals` (a 37 MB download), and keep its version pinned and
    current. The guide shows how, with its checksum.
  - `vals` signs in through the clouds' SDKs, where bh's other commands use their CLIs. In a job with
    more than one sign-in, the two could pick different ones. The guide says how to check.
  - A command that fails is harder to understand without its output. The guide says how to work with that:
    give the secrets to one small step, list known messages, and look at the output on your own machine.
  - A project with weak secrets has to replace them, or name each one, before it can use `--vals`.
  - bh only controls what bh shows. A command can still write a secret to a file or send it somewhere, and its
    environment can be read by other processes of the same user.
- **Next,** one pull request each:
  1. `bh run --vals`, with the step, the record and the withheld output. It's tested for free with the real `vals`
     and a throwaway OpenBao, and in CI against a stand-in for `vals`.
  2. A guide: choosing a store, setting each one up, signing in from GitHub and GitLab, and how running
     apps should get theirs. Its AWS and Azure parts join the list for the next cloud run.
  3. Perhaps: the whole output, encrypted with [`age`](https://github.com/FiloSottile/age) for a key that the
     pipeline doesn't have, to open on your own machine. It has to be worked out first.
- **Undo:** remove the option. `bh run -- vals exec` still works with the same file.

## Input

- Owner, 2027-01-01: "I think OpenBao is the cheap, self-hosted way but build-helpers tooling should
  accomodate the cloud options as well."
- The first draft proposed reading the stores in bh (option D), and asked whether to recommend `vals`
  instead. Owner, the same day: "bh can use vals as far as it is useful and extend for monitoring or
  logging as necessary, that should follow our paradigm".
- Asked whether `bh run --vals` is only `vals` wrapped with bh, and told that it is, except that bh starts
  the command, the owner confirmed it: "start building --vals, and make sure the '--vals' caveat is properly
  documented in build-docs".
- Choosing `vals` also settled the draft's other two questions. bh only reads secrets, as `vals` does. Google's Secret
  Manager needs no decision, because `vals` already reads it.
- On the first version, which hid secrets with a filter and documented its limits, the owner, the same day:
  "This is unacceptable. All secrets must be hidden before this change can be put in a PR".
- Asked whether failures could be easier to diagnose "while keeping the secrets safe", and offered the list of
  known messages and encrypted output. The owner chose to add the list now.
- On weak secrets, the owner, the same day: "Should bh ensure that secrets are actually viable and secure enough for
  use, even in development situations? There may be situations where short strings are secrets, but most of the
  time secrets should be secure strings". Offered a check with exceptions by name: "yes, add the check with the
  12-character minimum and --allow-weak".
