# Repository alignment

`tasks/align` compares GitHub repositories with a written policy. What the commands do, and the
policy's format, are in [Align](../helpers/align.md).

The policy is data that lives outside `bh`. The code only knows *kinds* of check, so what's expected
of a set of repositories can change without a new `bh`:

```text
projects.json ─┐
               ├─►  LoadPolicy  ─►  Run  ─►  Report  ─►  text, markdown or JSON
rules.json    ─┘                     │
                                 GitHub's API, reading only
```

It uses [`github.Client`](/code/tasks/github/#type-client) for its requests, which makes it one of two
groups that import another.

## Commands

`tasks/align/align.go` is the group's `Command`, with an overview in the package comment.

`tasks/align/commands.go` is `bh align check`. `checkCmd` checks the usage, loads the policy, picks the
projects with `selectProjects` (by suite, then name), runs the checks and prints the report. It prints
before it fails, so a pipeline can keep the output. Completion reads the policy too, to offer project
and suite names.

## The policy

`tasks/align/policy.go` holds the types and [`LoadPolicy`](/code/tasks/align/#func-loadpolicy), which is
strict in two steps, because a rule that's silently ignored looks just like one that passes:

1. **Decoding.** `decodeFile` and `decodeStrict` reject a field `bh` doesn't know, so a typo is an
   error.
2. **References.** `validate` checks that every suite, profile, project and rule that's mentioned
   exists, and that every exception has a reason. It collects all the problems, so you can fix them in
   one go.

`checkSource` also makes sure that each rule's `source` leads to a real heading, so a rule can't outlive
its explanation. `anchors` works out the anchors GitHub gives headings, skipping code blocks.
`rulesFor` picks the rules for a project's profile, and `sortedKeys` keeps the output in a fixed order.

## Kinds of check

In `tasks/align/checks.go`, a [`Check`](/code/tasks/align/#type-check) holds a `checker`: something that
can validate its own fields, and run against a repository. `UnmarshalJSON` picks the type from the
check's `kind`, then decodes it strictly, so each kind accepts only its own fields.

`run` returns two different things: *what's wrong*, or an *error* when it couldn't tell. Keeping them
apart is what stops a missing permission from being reported as aligned.

| Type | Worth knowing |
| --- | --- |
| `repositorySetting` | A setting GitHub left out is an error, since it leaves out what the token may not see |
| `branchRules` | Puts the rules of every ruleset together first. All of them apply, so one that's strict enough about merge methods will do. `without` compares the required checks both ways |
| `fileCheck` | Reads the file only if it has to contain something |
| `workflowsMatch` | Looks at the decoded values, so a comment can't match |
| `workflowPermissions` | Accepts permissions at the top, or on every job (`everyJobHasPermissions`) |
| `workflowVersion` | Finds the variable in any `env` block, at any level |

`walk` visits every value in a decoded workflow, for the last kinds.

**To add a kind,** write a type with `validate` and `run`, add its case to `UnmarshalJSON`, list it in
the comment on `Check` and on the helper page, and add it to
`tasks/align/starter/rules.schema.json`. A test compares the schema's fields with the code's.

## Reading a repository

`tasks/align/repository.go` reads one repository, each part only when a check asks for it, and once:

- `openRepository` gets the settings, which also shows whether the token can see the repository.
- `files` lists the whole branch in one request (`readTree`). A missing branch, or a list GitHub cut
  short, is an error, so neither passes for a missing file.
- `read` gets one file, and `workflows` decodes every workflow (`readWorkflows`).
- `branchRules` gets a branch's rules from every ruleset.

`isNotFound` recognises a 404, which GitHub also sends for things the token isn't allowed to see. The
messages say both.

## Running the checks

`tasks/align/run.go` has [`Run`](/code/tasks/align/#func-run). It checks up to four projects at a time
(`parallel`), each with its own `repository`. A project that can't be read is in the report as
unchecked, so it doesn't hide the others.

- `checkProject` goes through the rules for one project. An exception is reported with its reason,
  and nothing is checked.
- `checkRule` runs one rule's checks. If one finds drift and another can't run, the rule has drifted.
- `undeclared` finds repositories the policy doesn't mention, using `listRepositories`. An empty list
  there is an error: it means the token can't look.

## The report

`tasks/align/report.go` defines the [`Report`](/code/tasks/align/#type-report) and prints it. `JSON`
prints everything; `Text` and `Markdown` print what needs attention, by suite (`suites`), unless `all` is
set. [`OK`](/code/tasks/align/#func-report-ok) decides the exit code: anything drifted, unchecked or
undeclared fails.

`word`, `quiet`, `cell` and `undeclaredLines` each format one piece. `cell` escapes text for a Markdown
table, because details can hold text from the repositories.

## Starting a policy

`tasks/align/init.go` is `bh align init`. It checks that none of the files exist (`checkNew`), lists the
owner's repositories, and builds a policy from them: `starterPolicy` excludes archived ones and forks,
and takes the most common default branch. `writeStarter` writes the files, filling in the templates
(`render`), then loads the result with `LoadPolicy`, so it never reports success for a policy that
doesn't work. `writeNew` can't overwrite a file, even one created since the check.

The files it writes are compiled into `bh`:

| File | What it is |
| --- | --- |
| `tasks/align/starter/README.md` | A section for each starter rule, which the rules link to |
| `tasks/align/starter/rules.json` | Three rules most repositories can use |
| `tasks/align/starter/projects.schema.json`, `tasks/align/starter/rules.schema.json` | JSON Schemas, for completion and checks in an editor |

`projects.json` isn't there, since it's made from the repositories.

## Tests

`tasks/align/align_test.go` covers decoding and heading anchors. `tasks/align/command_test.go` runs
`check` against a fake GitHub API, for aligned, drifted and unreadable repositories.
`tasks/align/init_test.go` covers `init`, and that the schemas match the code.
