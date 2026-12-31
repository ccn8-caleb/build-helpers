# Terraform and GitHub

Two groups that often work together: `bh tf plan-summary` writes a summary, and `bh gh` posts it. What
the commands do is in [Terraform helpers](../helpers/terraform.md) and
[GitHub helpers](../helpers/github.md).

## tasks/terraform

### `tasks/terraform/terraform.go`

The group's `Command`, and the three commands that run `terraform` itself. All of them use the
[runner](steps-and-reports.md#internalrunner), so they print the same status lines as `bh run` and can
write the same report.

- **Finding directories.** [`ModuleDirs`](/code/tasks/terraform/#func-moduledirs) returns every
  directory that has a `.tf` file, skipping hidden ones such as `.terraform`.
  [`TestDirs`](/code/tasks/terraform/#func-testdirs) keeps those with tests, looking where
  `terraform test` does (`hasTests`).
- **`eachDir`** runs `init -backend=false` and then one more command in each directory, as one step.
  It carries on after a failure and returns the directories that failed. `validateAllCmd` and
  `testAllCmd` are this with `validate` and `test`. Both fail when they find no directories, so a
  check can't pass by checking nothing.
- **`fmtCheckCmd`** is a single step over the whole tree, since `terraform fmt` is recursive.
- **Setup.** `stepRunner` and `reporter` create the runner, `addVerbose` and `addReport` add the flags
  the commands share, and `dirArg` and `completeDirs` handle the directory argument.

### `tasks/terraform/plan.go`

[`Summarize`](/code/tasks/terraform/#func-summarize) reads the output of `terraform show -json` into a
[`Summary`](/code/tasks/terraform/#type-summary) of four lists of addresses. A replacement is a change
with both `delete` and `create`, so that's tested first. Input without a `format_version` is rejected:
an unrelated JSON file would otherwise look like a plan with no changes, and pass the gate.

`Text` and `Markdown` print it, both using `counts` and `sections`. `planSummaryCmd` prints the summary
*before* it applies `--deny-destroy`, so a failed gate shows what it objected to.

### `tasks/terraform/coverage.go`

Terraform has no coverage tool, so [`MeasureCoverage`](/code/tasks/terraform/#func-measurecoverage)
reads the files with HashiCorp's own parser (`parseHCL`), without running terraform:

1. It counts the `validation` blocks of each variable.
2. It counts the test runs that name each variable in `expect_failures` (`expectedVariables`).
3. It puts the two together. A run counts once per variable, so three rules need three runs.

[`Coverage`](/code/tasks/terraform/#type-coverage) and
[`Validation`](/code/tasks/terraform/#type-validation) hold the result, and `Gaps` lists what's
missing. [`ReportCoverage`](/code/tasks/terraform/#func-reportcoverage) prints a line per directory and
returns the totals, which `coverageCmd` uses to pass or fail.

### Tests

`tasks/terraform/terraform_test.go` covers plan summaries and finding directories,
`tasks/terraform/coverage_test.go` the coverage counts, and `tasks/terraform/command_test.go` the
commands against a fake `terraform`.

## tasks/github

`tasks/github/github.go` is the group's `Command`. `output` and `env` are one function called twice.

### `tasks/github/files.go`

GitHub Actions takes outputs, variables and summaries through files, whose paths are in environment
variables.

- `kvFileCmd` builds the `output` and `env` commands. It formats all the pairs before writing any, so a
  bad one can't leave half of them written. `KEY=-` takes the value from stdin.
- [`FormatKV`](/code/tasks/github/#func-formatkv) writes one pair. A value with several lines needs a
  delimiter, and `randomDelimiter` makes a new one each time, so that a value from outside, such as a
  commit message, can't contain it and add outputs of its own.
- `summaryCmd` appends files, or stdin, to the job summary.
- `appendEnvFile` does the writing. Outside Actions there's no file, so it prints instead, and you can
  try the commands on your machine.

### `tasks/github/comment.go`

[`Client`](/code/tasks/github/#type-client) is a small GitHub API client: `do` makes a request, and
[`UpsertComment`](/code/tasks/github/#func-client-upsertcomment) posts a comment or updates one. With a
marker, it puts a hidden HTML comment in the text. The next run finds that (`findComment`, page by
page until it does) and edits the comment instead of adding another.

`commentCmd` takes its defaults from the Actions environment (`prFromRef`, `envOr`) when the command
tree is built, not when it runs. The token is read only from the environment. `readBody` reads the
text from a file or stdin.

[`Get`](/code/tasks/github/#func-client-get) and [`APIError`](/code/tasks/github/#type-apierror) are
for [`bh align`](align.md), which reads through the same client and needs to tell a 404 from other
errors.

### Tests

`tasks/github/github_test.go` covers formatting and the update flow against a fake API, and
`tasks/github/command_test.go` runs the commands.
