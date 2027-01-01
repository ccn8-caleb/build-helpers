# Steps, runs and reports

How `bh` shows and records the commands it runs. Five packages build on each other, and two command
groups use them:

```text
internal/steps    a status line per step, with the output kept until it's needed
internal/tools    what bh knows about particular tools
internal/report   the JSON record of a command               (uses tools)
internal/runner   runs commands as steps, and records them   (uses all three)
internal/secrets  reads a command's secrets with vals

tasks/run         bh run, built on the runner and secrets
tasks/report      bh report, which reads the records back
```

The commands' behaviour is in [Running any command](../helpers/run.md) and
[Reports](../helpers/report.md), and the reasoning in
[decision 004](../decisions/004-wrap-tools-with-bh-run.md), and for secrets
[decision 006](../decisions/006-read-secrets-with-vals-in-bh-run.md).

## internal/steps

`internal/steps/steps.go` makes work across many directories readable: a line for each step that
passes, and the whole output of one that fails.

**Modes.** [`ModeFor`](/code/internal/steps/#func-modefor) picks one: `Verbose` streams everything,
`Quiet` prints lines only, and `GitHub` is `Quiet` with each passing step's output in a collapsed log
group.

**[`Reporter.Run`](/code/internal/steps/#func-reporter-run)** runs a function as a step. Except in
`Verbose`, it points `execx.Stdout` and `execx.Stderr` at a buffer while the function runs, then puts
them back. That's how it captures the output of any tool without the caller passing writers around,
and why steps must run one at a time. If the error isn't a tool's own exit (the tool is missing, say),
it's printed too, since the output won't explain it.

**[`Reporter.RunTimed`](/code/internal/steps/#func-reporter-runtimed)** does the same for `bh run`,
with more to report. In order, it:

1. runs the function and times it, keeping all the output, or the last 64 KiB in `Verbose` (through
   [`execx.Tee`](foundations.md#internalexecx))
2. asks `summary` for a short note about the output
3. decides the status. An exit code listed in `pass` isn't a failure, but gets its own word, such as
   `changes`
4. prints the line, with the output after it if the step failed

**Live output.** `capture` holds the output, and can go live: it then shows what it has and passes on the rest as it
comes, and the step's end doesn't show it again. That happens when the step has run for `LiveAfter` (a timer calls
`show`), when it has written more than `LiveSize` (in `Write`), or when it's being stopped
([`ShowNow`](/code/internal/steps/#func-reporter-shownow)). Output that `bh` still holds is lost if `bh` is killed, and
fills its memory, so from then on it keeps only the last 64 KiB. Both limits are off unless the caller sets them.

It returns a [`Result`](/code/internal/steps/#type-result), whose `ExitCode` and `Signal` follow the
shell's convention: a process ended by signal *n* exits 128 + *n*.

**Helpers:** `FormatDuration` (`4.2s`, `2m05s`), `tailBuffer` (keeps the last bytes written to it),
[`LastLine`](/code/internal/steps/#func-lastline) (builds a `summary` that finds a tool's own summary
line) and `indent`.

`internal/steps/steps_test.go` checks the exact output in each mode.

## internal/tools

Everything `bh` knows about particular tools. `bh run` works with any command; it does more for one
that's listed here.

### `internal/tools/tools.go`

[`Tool`](/code/internal/tools/#type-tool) says what there is to know about one, and `table` has an entry
for each:

| Fields | What they say | Used by |
| --- | --- | --- |
| `LongFlags`, `Subcommand`, `Nested` | How its command line is built | `internal/report` |
| `Safe` | The flags whose values may go into a record | `internal/report` |
| `CIEnv` | Variables to set in CI | `internal/runner` |
| `ChangesCode` | The exit code that means "it worked, and there are changes" | `internal/runner` |
| `Summaries` | How to read the counts from each subcommand's output | `Summary` |

[`For`](/code/internal/tools/#func-for) looks up a command's tool. One that isn't in the table is a
`Tool` with nothing filled in, which every caller handles as "assume nothing". `FlagName` and
`TakesWord` answer the two questions `internal/report` has about an argument.

**To teach `bh` a new tool,** add an entry to `table`. Every field is optional. Leave a flag out of `Safe`
if its value could ever be a secret.

### `internal/tools/terraform.go`

The largest entry, shared by `terraform` and `tofu`, so it has its own file: the flags, the CI
variables, `planChangesCode` for `plan -detailed-exitcode`, and the patterns of the summary lines that
`test`, `plan`, `apply` and `destroy` print. `planSummary` also reads "No changes." as three zeros.

### `internal/tools/summary.go`

[`Summary`](/code/internal/tools/#func-summary) removes colour codes and hands the output to the
subcommand's reader. `lastMatch` makes such a reader from a pattern: it takes the last matching line and
reads it as `N word` pairs. A line it can't read fully gives no summary rather than a partial one.
[`FormatSummary`](/code/internal/tools/#func-formatsummary) prints the counts, always in the same order.

`internal/tools/tools_test.go` checks the readers against sample output, the rules for arguments, and
that an unknown tool gets nothing.

## internal/report

`internal/report/report.go` defines the report file and decides what may go into it.

**The format.** A [`Document`](/code/internal/report/#type-document) is a schema number and a list of
[`Record`](/code/internal/report/#type-record)s. `CIOf` turns the detected CI system into the record's
`ci` field. Adding a field is safe; any other change to them needs a new `Schema`.

**Unfinished records.** A record is written twice: when its command starts, as
[`Unfinished`](/code/internal/report/#constants), and when it ends. The second takes the place of the first, which
`Append` finds by its run ID, since a run has one command going at a time. If `bh` is killed in between, the first
stays, and that's how a later step can tell.

**Writing.** [`Append`](/code/internal/report/#func-append) reads the file, adds the records, writes a
temporary file next to it and renames that over the original, so a reader never sees half a report.
It refuses a file that isn't a report it understands, rather than overwrite it. `Parse` is the
reading half, shared with `bh report`.

**Keeping secrets out.** A command line can hold a token anywhere, so a record doesn't store the
command line. [`CommandWords`](/code/internal/report/#func-commandwords) returns only what's known to be
safe, and counts what it left out. The work is in `describe`, which goes through the arguments once:

| Argument | Recorded |
| --- | --- |
| A plain word at the start (`rollout status`) | Yes, until the first argument that isn't one |
| A flag's name | Yes, if it can only be a name. `-pS3cret` might be `-p` with a password, so it isn't |
| A flag's value | Only for flags listed as `safe` for that tool, and only if it looks like a path, name or number |
| Anything else | No, only counted |

Which flags are safe, and how a tool's command line is built, comes from
[`internal/tools`](#internaltools). A tool that isn't there gets the strictest treatment, so adding one
records more, and forgetting one never leaks.
[`Name`](/code/internal/report/#func-name) uses the same walk to name a step (`terraform plan`).

`internal/report/report_test.go` covers what is and isn't recorded, and the files `Append` refuses.

## internal/runner

### `internal/runner/runner.go`

A [`Runner`](/code/internal/runner/#type-runner) runs the steps of one `bh` command.
[`Runner.Step`](/code/internal/runner/#func-runner-step) takes one or more commands, such as
`terraform init` then `terraform test`, and runs them as one status line. It stops at the first that
doesn't pass, and adds a record for each one that ran.

- Only the **last** command's special exit codes count for the status line, so a failing `init` can't
  pass for a plan's "changes".
- If a record can't be written, the step's result still stands. The error is printed after the status
  line and kept in `ReportErr`, and the calling command fails because of it.

`command` runs one command and fills in its record. The outcome is `ok`, `changes`, `failed`, or
`error` when it couldn't start (exit code 127, as in a shell). `exec` starts the process: with bh's
own stdin, so prompts work, with extra variables from `AutomationEnv`, and with a copy of the output
going to `tail` (by [`execx.Tee`](foundations.md#internalexecx)), which keeps the end of it for the summary. `bh run --vals` changes that with two
fields: `Vars` adds the secrets to the environment, and `Withhold` has the output thrown away,
and takes away the variables in `githubFiles`, through which a step can show something on GitHub. With `Messages`, the output goes to a `finder` instead, and
`Step` prints what it found when the command fails.

[`execx.StartWrapped`](foundations.md#internalexecxwrappedgo) runs it, and stops it with care when the context ends:
only after `Grace` without output is it killed ([`DefaultGrace`](/code/internal/runner/#constants) if that isn't set).
`why` puts what stopped `bh` into words. `signalWait` is for GitLab, which signals the command itself: `bh` then holds
back its own signal, because a second one makes terraform quit without saving.

**Out of memory.** `command` asks [`execx.MemoryKills`](foundations.md#internalexecxmemorygo) before and after. If the
count went up and the command failed, the record and the status line say so.

[`Runner.Work`](/code/internal/runner/#func-runner-work) is a step that `bh` does itself with the help of a
tool, such as reading secrets: it gets a status line and a record like a command's, but the tool's output
goes to `bh`, or nowhere, and not to the log. `record`, `addStarted`, `add` and `warnLost` are what it shares with `Step`:
making a record, writing it at the start and at the end, and saying so when it couldn't be written. Live output is off
here, and for a command that got secrets.

### `internal/runner/finder.go`

`finder` looks for known messages in output that isn't shown, and keeps only which ones it found. Output arrives in
pieces, so each stream keeps the end of the last piece, one byte too short to hold a whole message. Stdout and
stderr are searched apart, and share one list of what was found, in order.
`internal/runner/finder_test.go` checks it with the output cut up in different ways.

### `internal/runner/tools.go`

Applies what [`internal/tools`](#internaltools) knows to a run, and fills in the record's small fields:

- [`PassCodes`](/code/internal/runner/#func-passcodes) gives the exit codes that aren't failures, with
  the word to show for each.
- [`AutomationEnv`](/code/internal/runner/#func-automationenv) gives the variables to add in CI, leaving
  out any that are already set.
- `newRunID` and `buildID` fill in two record fields, and `startError` marks a command that never
  started.

### Tests

`internal/runner/runner_test.go` runs steps with real shell commands; `internal/runner/tools_test.go`
checks the exit codes, the CI variables and the record fields.

`internal/runner/output_test.go` checks that no output is lost. The test binary runs itself as a command that writes
random lines to both streams at once, and every line has to arrive, in every mode. Others check the order, bytes that
aren't ordinary text, a log that doesn't wait when it's full, and that a stopped step shows its output in time. To
try many more random runs: `go test -run NoOutputIsLost -count 50 ./internal/runner`.

## internal/secrets

What `bh run --vals` needs to give a command secrets without ever showing one.

### `internal/secrets/secrets.go`

It has one entry point, [`Load`](/code/internal/secrets/#func-load), which reads a
`vals` file and every secret in it, and returns a [`Set`](/code/internal/secrets/#type-set). It:

1. reads the file as it is, for the names and addresses (`readFile`)
2. runs `vals eval` and decodes the JSON it prints. `run` catches its messages as well as its output, so
   nothing from `vals` reaches the log
3. if `vals` failed, has `explain` say why. That picks a sentence of `bh`'s own from `reasons`, by what `vals`'
   message contains, and adds the names of the variables whose address is in it. `vals`' own words are never
   used, since they can quote a secret
4. checks each variable (`newSet`). It's an error if a secret is empty (`secretsIn` also finds an
   empty password inside a URL), if a value isn't a single one (`text`), or if the address is still there,
   which is what `vals` does with a store it doesn't know

`address` is `vals`' own pattern for finding an address in a value. A variable without one is a setting, not a
secret, so it isn't counted.

The `Set` then answers what `bh run` asks: `Env` for the command, and `Replaces` for variables that were already
set. [`Version`](/code/internal/secrets/#func-version) is for the record.

### `internal/secrets/messages.go`

For `--messages`. [`ReadMessages`](/code/internal/secrets/#func-readmessages) reads the list, and refuses messages
so short that a list of them could spell out a secret.
[`Set.Tellable`](/code/internal/secrets/#func-set-tellable) leaves out every message that overlaps a secret, a
part of one (the password in a URL) or a line of one. Nobody is told which, since "this one was left out" would
confirm a guess as well as "this one was found" does. For the same reason it returns an empty list, not nil, when
all are left out: the caller then says "none", as it does for any other list.

### `internal/secrets/strength.go`

Refuses secrets that are plainly weak. [`Set.CheckStrength`](/code/internal/secrets/#func-set-checkstrength) names
the variables that have one, except those given to `--allow-weak`. It never says what's wrong with a secret, since
whoever reads the log would know what to guess. It checks what `secretsIn` found, so the password in a URL is
checked without the URL.

`isWeak` is the rule: at least `minLength` characters, and at least `minEffective` by `effective`, which counts an
easy part as one. `period` finds a secret that repeats itself, `sequence` a run such as `1234` or `aaa`, and `word` a
word from `commonWords`, also with the `lookalikes` in it (`p@ssw0rd`). To refuse another word, add it to that list.
The rule is explained to users in [Weak secrets](../helpers/run.md#weak-secrets), which the error links to
(`StrengthDocs`), so change them together.

### The rule, and its tests

**When you change this package,** keep to its one rule: an error, a note or a record holds names, and words
written here, and nothing that came from a store, from `vals` or from the file's values.

`internal/secrets/secrets_test.go` gives it `vals`' real messages with a secret added to each, and checks that
none of it comes back. `internal/secrets/messages_test.go` checks the list, and what may be told.
`internal/secrets/strength_test.go` has secrets that must be refused and that must pass, the examples in the user's
page, and thousands of random ones, which must always pass.

## tasks/run

`tasks/run/run.go` is `bh run`, a thin layer on the runner:

1. `Command` defines the flags. The tool's command must come after `--`, and nothing before it, so
   `bh`'s flags and the tool's never mix.
2. `run` picks the directories: the current one, `-C`'s, or every match of `--each` (`matchDirs`).
   No match is a failure, so a check can't pass by checking nothing.
3. With `--vals`, `readSecrets` reads the secrets as a first step, gives them to the runner and has it
   withhold the command's output. If reading fails, or a secret is too weak, nothing runs.
4. It runs one step per directory, going on after a failure but not after Ctrl-C.
5. It works out the exit code. For one directory that's the tool's own. With `--each` it's `1` if any
   failed, or the tool's "changes" code if some had changes and none failed.

`mode` streams the output on your machine, so prompts work, and prints status lines in CI.

`tasks/run/command_test.go` covers exit codes, signals, `--each`, `--vals` and lost reports. `TestRunValsShowsNoOutput`
runs a command that prints its secrets in a dozen forms, and checks that `bh` prints exactly what it does for a
command that prints nothing. `TestRunValsMessages` puts guesses at a secret in the list, and checks that right and
wrong ones look the same. `TestRunValsWeak` checks that an exception counts for its own variable only.

## tasks/report

`tasks/report/report.go` is `bh report`. `summaryCmd` reads a report from a file, stdin or
`BH_REPORT`, and prints it with [`Text`](/code/tasks/report/#func-text) or
[`Markdown`](/code/tasks/report/#func-markdown). Both take records and a writer, so they work without
the command.

- `Text` measures the columns first, then pads each one.
- `Markdown` starts with a heading that says whether everything passed, and escapes `|` in cells.
- Both add a Job column only when the records come from several jobs (`multipleJobs`), and end with
  the line from [`Totals`](/code/tasks/report/#func-totals).
- The small functions each format one cell: `details`, `duration`, `outcomeWord`, `outcomeMark`,
  `code`, `job`, and `commands` for "1 command" or "2 commands".

It exits `0` even when the report has failures: the steps that failed have already failed the job.

`tasks/report/command_test.go` checks both formats and each kind of input.
