# build-helpers

Go CLI (`bh`) of CI/CD helpers, grouped by tool under `tasks/<group>/`, built on Cobra.
Architecture and conventions: `docs/development/architecture.md` and `docs/development/adding-commands.md`.

Also follow the AI build rules in the private repository `ccn8-caleb/org-philosophy`
(`ai-build-rules.md`); its `docs/project-conventions.md` holds the branch, version and
changelog conventions this repository shares with the other concatn8 projects. If this
session can't read that repository, say so before starting.

## Commands

- `make check`: `go vet` + the tests with coverage (`tools/coverage.sh`: includes the docs link
  checker, fails below the floor in `tools/coverage-floor`)
- `make build`: builds `bin/bh`
- `make docs`: docs site on http://localhost:6060; rebuilds itself on code changes
- `make testenv-check`: fetches infra-nexus at `NEXUS_REF` (Makefile) into `testenv/.nexus`,
  validates its `environments/bh-e2e`, and compile-checks the e2e tests (CI runs it; needs
  terraform and github.com, no cloud access). The environments' Terraform lives in infra-nexus,
  not here: this repository holds the mechanism (fetch, apply, test, destroy, clean up).
- `make e2e-local`: the release scenarios and the autoscaler checks on a throwaway kind cluster (free,
  about 6 minutes; needs docker, kind and kubectl).
- `make e2e-aws` / `make e2e-azure`: create a real cloud environment, run `bh release` against it,
  destroy it. **Creates billed resources: only run when the user asks**, and check nothing is left
  behind afterwards. Details: `docs/guides/reference-environments.md`.
  `E2E_SECRETS=openbao` takes short-lived credentials from Kintsugi's OpenBao instead of the CLIs'
  sign-ins (`testenv/cmd/baoenv`; needs `OPENBAO_TOKEN_FILE`).
- Pushes to `master` deploy the docs to https://build-docs.concatn8.com (`.github/workflows/docs.yml`).
  `development` and PRs run gofmt, vet and tests only.

## Releases

- Versioning: patch bump per release (0.1.1, 0.1.2, …) in `internal/version/version.go` plus a
  `## [x.y.z] — YYYY-MM-DD — Title` entry at the top of CHANGELOG.md (a test enforces it, so CI
  does too). Minor bumps only when the user calls a milestone. 0.x is alpha (`Stage`).
- **Don't bump the version or write CHANGELOG entries by hand.** Every PR into `development` adds a
  change file under `changes/` (format: `changes/README.md`; CI runs `bh changelog check`; the
  `no changelog` label skips it). Opening the `development` → `master` PR runs
  `.github/workflows/release.yml`, which bumps the version and writes the entry with
  `bh changelog release`. The PR title is the entry's title; a `minor` label is a milestone, a
  `maintenance` label releases with no change files. Editing the prepared entry's wording during
  review is fine.
- Branches: feature → `development` (checks only) → `master` (deploys).
- Every push to `master` is a release: CI fails it if `v<Version>` is already released (bump first),
  then tags it `v<Version>` automatically (`bh changelog tag`), so `go install …@latest` = master.
  Don't tag by hand.
- Details: `docs/development/releasing.md`.

Go 1.27 lives at `/usr/local/go/bin`. `go.mod` targets 1.26, the oldest Go release that still gets
security fixes, so don't use newer language or library features. CI installs exactly that version
(`go 1.26.0`), which proves bh builds with the oldest Go it supports. Move it up when a Go release
drops out of support, or when a dependency's fix needs it.

## Keep the docs current

Every change that adds or alters behaviour updates the docs **in the same change**:

- The command reference (`/reference/...`) is generated from the code. Keep each command's `Short`,
  `Long`, `Example` and flag help accurate. No backticks in flag help (pflag treats them as the
  value placeholder).
- `docs/helpers/<group>.md` explains how each command works: rules, edge cases, output, exit codes.
  New group → new page.
- `docs/get-started.md` is the first lesson. A test runs its commands and compares their output with the
  page, so a change to what they print changes the page too.
- `docs/guides/` when a workflow or setup step changes. `docs/index.md` when groups or install
  steps change.
- `docs/development/` when internals or conventions change.
- `docs/codebase/` explains every file, section by section. A new file needs an entry (`go test
  ./cmd/docs` fails without one, and on one for a deleted file); when a file's logic changes, reread
  its section, which no test can check.
- Doc comments: every package needs a package comment and every declaration a doc comment,
  exported or not, `package main` included (`go test ./cmd/docs` enforces it). They're published as the
  code reference (`/code/...`). Start with the name, backticks for code, `[Name]`/`[pkg.Name]` for
  links. Details: `docs/development/code-reference.md`.
- Code pages list each group (constants, variables, functions, types; then the same under
  Internals) in source order, so put declarations in the order they should be read: an exported
  function before the helpers it uses. `TestCodePagesFollowSourceOrder` checks the pages.
- Link pages with relative `.md` links and the reference with `/reference/bh/<group>/<command>/`.
  `go test ./cmd/docs` fails on broken links or anchors.

## Conventions

- Every command gets a test in its package's `command_test.go` that runs it through Cobra with
  `internal/clitest` fakes for the tools it calls (details: `docs/development/architecture.md#testing`).
  Raise `tools/coverage-floor` when coverage goes up; never lower it to pass.

- Bad usage → `cli.Usagef` / `cli.Args(...)` (exit 2). A check that finds problems → `cli.Failf` (exit 1).
- Output through `cmd.OutOrStdout()` / `cmd.ErrOrStderr()`. External tools via `internal/execx` with `cmd.Context()`.
- Add shell completion for new args and flags. Completion that shells out must be fast and fail silently.
