# Code reference

The [code reference](/code/) documents every Go package in the repository, generated from the
source and its doc comments, the same text `go doc` and your editor's hover show. Use it to look
up how something works before changing it, or to find the pieces to reuse when extending `bh`.
For what each file does and how the parts work together, read
[Inside the code](../codebase/index.md); for the conventions, [Architecture](architecture.md).

## What's on a page

Each package under `internal/`, `tasks/`, `cmd/` and `testenv/` gets a page at `/code/<path>/`, for example
[`/code/tasks/docker/`](/code/tasks/docker/):

1. The import path and the package comment.
2. A table of the package's source files, with what each one declares.
3. **The exported API:** constants, variables, functions, then types with their methods. Each one
   shows its Go declaration (struct fields with their comments), its doc comment, and a link to the
   exact line of source on GitHub.
4. **Internals:** the unexported declarations, in the same layout. They're not the package's API,
   but they're what you read and change when extending it. Unexported methods of an exported type
   are under **Methods of** *Type*.

**Each group is in source order:** by file, in the order of the source file list, then by line.
So a page reads in the order the code is written, and moving a declaration in the code moves it on
the page. This differs from `go doc` and pkg.go.dev in two ways: they sort by name, and they list a
function that returns a type (a constructor) under that type. Here every function stays under
**Functions**, and only methods sit under their type. To change where something appears, move it
in the code.

`TestCodePagesFollowSourceOrder` in `cmd/docs` checks every package's page: each declaration
appears once, each group is in source order, and each type's methods are in source order.

Programs under `cmd/` (`package main`) export nothing, so their pages list every declaration in one
section.

The source links point at the `master` branch, which is what the published site documents. In the
local preview they still point at `master`, so a line you've just added or moved won't match until
it's merged.

## How it stays current

Nothing is generated into the repository. The docs server parses the packages with the standard
library (`go/parser`, `go/doc`, `go/doc/comment`) every time it builds the site, the same way the
[command reference](/reference/bh/) is built from the Cobra tree. A new package appears in the
sidebar on its own. In `make docs`, saving a `.go` file rebuilds the server, so an edited comment
shows on the next reload. The generator is in `cmd/docs/code.go`.

## The rule: document every declaration

**Every package needs a package comment, and every constant, variable, function, type and method a
doc comment, exported or not.** That includes programs (`package main`, such as `cmd/bh`). Tests are
exempt.

`go test ./cmd/docs` enforces this (`TestEverythingDocumented`), so `make check` and CI
fail on a gap and name it:

```text
code_test.go:36: tasks/docker: func ParseRegistry has no doc comment
```

For constants and variables, a comment on the group (`const ( ... )`) covers all of it, and so does
a trailing comment on the line.

Unexported code is on the page under **Internals**, and it's where most of the logic is. A comment
that only repeats the name helps nobody: say what the declaration is for, or why it's needed.

A second test, `TestEveryFileInTheWalkthrough`, checks that every file in the repository is described
under [Inside the code](../codebase/index.md).

## Writing doc comments

Doc comments follow the [Go conventions](https://go.dev/doc/comment), plus this repository's habit
of backticks for code:

```go
// ParseRegistry reads a registry URI and works out its cloud provider from
// the host. provider, when not empty, must agree with what the host shows,
// or be "generic" to log in with a username and password regardless.
func ParseRegistry(uri, provider string) (Registry, error) {
```

- **Start with the name** and say what it does, in full sentences: "ParseRegistry reads ...".
- **Say what isn't in the signature:** what an empty value means, which errors it returns, what it
  runs, who calls it.
- **Backticks become code spans:** `` `bh docker push` `` renders as `bh docker push`. Go's tools
  show them as plain backticks, which reads fine in an editor too.
- **`[Name]` links to a declaration** in the same package, and `[pkg.Name]` (such as
  `[cli.FlagEnv]`) to one in another package of this module, as long as the file imports that
  package. The site turns these into links to the right heading on the code page. Links to other
  packages, like `[cobra.Command]`, go to pkg.go.dev.
- **Indented lines are code blocks**, for example a usage line in a package comment.
- **A package comment can have headings:** a line `# Heading` on its own, with blank lines around
  it.

The package comment for [`tasks/docker`](/code/tasks/docker/) is a good model for a task group: it
names the functions that hold the logic, which is where a reader should start.

## Reading it locally

The same comments are available without the site:

```sh
go doc ./tasks/docker                 # package summary
go doc ./tasks/docker ParseRegistry   # one declaration
go doc -all -u ./internal/cli         # everything, including unexported
```
