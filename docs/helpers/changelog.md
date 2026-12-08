# Changelog helpers

`bh changelog` keeps release notes conflict-free with several contributors. Every pull request
describes its change in its own file under `changes/`. At release time, the files become the next
version and its `CHANGELOG.md` entry, so nobody writes either by hand, and nobody opens a pull
request just to bump a version. Source: `tasks/changelog/`.

This is how build-helpers itself is released: see [Releasing](../development/releasing.md).

## Change files

A change file is Markdown with the sections of a changelog entry, each with list items:

```markdown
### Added

- **`bh changelog`.** Change files per pull request, merged at release.

### Fixed

- **`bh release --region` help.** It said ECS deploys default to the registry's region.
```

- **Sections:** `### Added`, `### Changed`, `### Deprecated`, `### Removed`, `### Fixed` and
  `### Security` ([Keep a Changelog](https://keepachangelog.com/)'s), in any order and any number.
- **Items** start with `- ` (or `* `). Lines that follow, up to the next item, heading or blank
  line, continue the item.
- **Nothing before the first heading**, and no other headings: the entry's title and summary
  belong to the release, not to one change.
- **Files** are the `.md` files directly in the directory (`--dir`, default `changes`), except
  `README.md`, which can explain the format to contributors. Name them after the change.

## Check a pull request

[`bh changelog check`](/reference/bh/changelog/check/) parses every change file and fails (exit 1)
on one that breaks the rules above, naming the file and line. With `--base`, it also fails unless
the commits since that ref add or change a change file:

```sh
bh changelog check --base origin/development
```

That's the check for pull requests into `development`. With [`--units`](#release-modules-one-by-one),
each unit with a changed file needs a change file of its own. It compares with `git diff --name-only
<base>...HEAD`, so the checkout needs the base branch's history (`fetch-depth: 0` in
`actions/checkout`). Changes users won't notice can skip it: build-helpers' workflow skips `--base`
for pull requests with the `no changelog` label.

## Prepare a release

[`bh changelog release`](/reference/bh/changelog/release/) prints the version it prepared:

```sh
bh changelog release --version-file internal/version/version.go --title "Release: faster deploys"
bh changelog release --version-file site/js/core/version.js --released-ref origin/master --title "Bookshelf" --minor
```

**How it works**

1. **The current version** comes from `--version-file`: a Go `const Version = "x.y.z"`, a
   JavaScript `export const APP_VERSION = 'x.y.z';`, or a file holding only the version (a
   `VERSION` file). Exactly one must be there.
2. **Released or not.** Without `--released-ref`, the version is released if the git tag
   `v<version>` exists (installable tools tag every release), or `<--tag-prefix>v<version>` with a
   prefix. With `--released-ref`, it's released
   if that ref's copy of the version file has the same version: for deployed sites, which don't
   tag, `origin/master`.
3. **A released version** is bumped: one patch, or with `--minor` one minor (`0.6.15` → `0.7.0`).
   A new entry goes above the newest one in `--changelog` (default `CHANGELOG.md`):
   `## [x.y.z] — date — title`, then `--summary` if given, then the change files' items merged
   section by section, in Keep a Changelog's order and file-name order. `--title` is required; a
   leading `Release:` or `Release x.y.z:` is dropped and the first letter capitalised, so a pull
   request title works as it is.
   `--date` defaults to today (UTC).
4. **An unreleased version** was already prepared: the change files' items are added to its
   existing entry, whose heading and summary stay, and the version doesn't move. This is what
   happens when changes reach `development` while the release pull request is open. With no
   entry yet (a first release, such as a new module at `0.1.0`), one is created, and `--title` is
   required.
5. **The change files are deleted.** `README.md` stays.

With no change files, an unreleased version has nothing more to do (exit 0, the version printed),
and a released one fails: there's nothing to release. With `--allow-empty` it's a **maintenance
release** instead: bumped as usual, with one `### Changed` item saying there are no user-facing
changes (build, CI or upkeep only). Use it when only changes without change files are waiting.

Exit codes: 0 prepared (or nothing more to do), 1 a bad change file, version file or changelog, or
nothing to release, 2 bad usage, such as a new release without `--title`.

## Tag a release

[`bh changelog tag [COMMIT]`](/reference/bh/changelog/tag/) is the last step of a release, run on
the release branch: it tags `COMMIT` (default `HEAD`) `<--tag-prefix>v<version>` and pushes the tag
to `origin`. The tag is annotated with the changelog entry's title, as
`<--name> <version> <stage>: <title>`; the stage is a Go version file's `const Stage`, if any.

```sh
bh changelog tag --check --version-file internal/version/version.go         # the version gate
bh changelog tag "$GITHUB_SHA" --version-file internal/version/version.go --name bh
```

| The tag on `origin` | `tag` | `tag --check` |
| --- | --- | --- |
| Doesn't exist | Creates and pushes it | Passes: a new release |
| Points at `COMMIT` | Nothing to do (a re-run) | Passes |
| Points at another commit | Fails, tagging nothing | Fails: the version is already released, so it wasn't bumped |

`--check` is the **version gate**: run before deploying, it stops a change that reached the
release branch without a prepared release. A local tag of the same name is reused if it points at
`COMMIT`, and never moved if it doesn't. Tags are never moved or deleted.

The job needs push access (`contents: write`) and a git committer identity
(`GIT_COMMITTER_NAME`, `GIT_COMMITTER_EMAIL`). Exit codes: 0 tagged, nothing to do or (with
`--check`) a new release; 1 already released elsewhere, no changelog entry for the version, or a
git failure; 2 bad usage.

## Release modules one by one

A repository of modules can release each one on its own: a version, a changelog and tags per
module, so a module's version only moves when it changes. `--units GLOB` on `check`, `release`
and `tag` makes every directory matching the glob that holds a `VERSION` file a **unit**:

| Unit `D` | |
| --- | --- |
| Version | `D/VERSION`, holding only the version (`0.1.0`) |
| Changelog | `D/CHANGELOG.md`, created at its first release |
| Change files | `D/changes/` |
| Tags | `D/v<version>`, e.g. `modules/aws/eks/v0.1.3` |

```sh
bh changelog check --base origin/development --units 'modules/*/*'
bh changelog release --units 'modules/*/*' --title "Zone spread for EKS"
bh changelog tag "$GITHUB_SHA" --units 'modules/*/*'
```

- **`check`** validates every unit's change files. With `--base`, a unit with a changed file
  needs a change file of its own: a pull request that changes two modules adds one to each.
  Changes to a unit's own `changes/`, `CHANGELOG.md` and `VERSION`, and changes outside the units,
  need none.
- **`release`** releases each unit that has change files, as above, all with the same `--title`
  and `--summary`, and prints a line per unit released: `modules/aws/eks 0.1.0`. Units with no
  change files are left alone, and a run where none has any isn't a failure: nothing to release.
  `--allow-empty` doesn't apply.
- **`tag`** tags every unit whose version has no tag yet, with `--name` defaulting to the unit's
  directory. A unit whose version is already tagged didn't change in this release, so it's
  skipped rather than failing the gate: the gate is `check` and `release`, which bump every
  changed unit.
- **Finding no unit is a failure,** so a mistyped glob doesn't pass as "nothing changed".
  `--units` can't be combined with `--version-file`, `--changelog`, `--dir` or `--tag-prefix`:
  each unit has its own.

## In a workflow

build-helpers runs `release` from `.github/workflows/release.yml` on the pull request from
`development` into `master`. It checks out `development` with its tags, passes the pull request's
title and the first paragraph of its description, adds `--minor` for a `minor` label and
`--allow-empty` for a `maintenance` label, commits the
result to `development`, comments on the pull request with the entry and the change files it took
(a new comment each time, so a release that grows after review notifies the reviewer), and runs
the checks on it.

A push made with the workflow's own `GITHUB_TOKEN` starts no other workflows (GitHub's rule against
loops), so the workflow checks its own release commit rather than relying on the usual checks, and
the release is checked again when it reaches `master`. The job needs `contents: write`, and
`pull-requests: write` for the comment, which it posts with `bh github comment`.

On `master`, its `check` job runs `bh changelog tag --check` before anything deploys, and its `tag`
job runs `bh changelog tag "$GITHUB_SHA" --name bh`.
