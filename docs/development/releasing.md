# Releasing

`bh` follows the same versioning and branch flow as the other concatn8 projects (Kanji Nexus,
Avalon, Shaberi, Reibun), with one addition: because `bh` is installed with `go install`, **every
push to `master` is a release, and CI tags it automatically** (`v0.1.1`, `v0.1.2`, …). That way
`go install …@latest` always installs what's on `master`, and every earlier release stays
installable by version.

## Versions

The version lives in one place, `internal/version/version.go`:

```go
const Version = "0.1.0"
const Stage = "alpha"
```

- **Every release bumps the patch number:** 0.1.0, 0.1.1, 0.1.2, …
- **The minor number only moves for a [milestone](#milestones)** that's called out on purpose.
- **The 0.x series is alpha** (`Stage`): commands, flags and output may still change between
  releases. At 1.0, `Stage` is cleared and the usual semver promise applies: breaking changes
  need a major bump.

### Milestones

A release is a milestone, and bumps the minor number (0.1.19 → 0.2.0), when it changes what `bh`
is or does for the people using it. Size doesn't count: ten releases of new commands in an area
`bh` already covers stay patches. A release is a milestone when it:

- **Completes a decision record's change.** 0.2.0 completed
  [decision 004](../decisions/004-wrap-tools-with-bh-run.md): `bh run` made `bh` the wrapper every
  CI step runs through, with a report of each step.
- **Opens a new area,** something `bh` couldn't do at all before, such as its first support for a
  new platform. Another command in an area it already covers isn't one.
- **Reaches a milestone named in advance,** in a roadmap or plan.
- **Breaks something people pin or script against** (a flag, an output format, a report field)
  while `bh` is 0.x. Patches may break things in alpha too, but a minor bump makes a break hard to
  miss. From 1.0, a break needs a major bump instead.

Before the release pull request opens, check its change files against this list. If one fits, the
pull request gets the `minor` label and a title that names the milestone, not just the last change.

A missed milestone isn't renumbered: released versions are tagged, pinned and installed. The next
release takes the minor bump instead, and its entry says where the milestone began. 0.2.0 carries
the one missed at 0.1.18, where `bh run` shipped.

Every version needs an entry at the top of [`CHANGELOG.md`](/changelog/):

```markdown
## [0.1.1] — 2026-12-03 — Short title

One or two sentences on what this release is about.

### Added / Changed / Fixed / Removed

- **What changed:** why it matters to someone using `bh`.
```

`go test ./internal/version` checks that the current version has an entry in that format and
that it's the newest one. A version bump without a changelog entry therefore fails the tests, and
CI fails with it.

Nobody bumps the version or writes a `CHANGELOG.md` entry by hand, though. Both are written at
release time from change files. Editing a prepared entry's wording is fine.

## Change files

Every pull request into `development` describes its change in a file under `changes/`, named after
the change, with the sections of a changelog entry:

```markdown
### Fixed

- **`bh release --region` help.** It said ECS deploys default to the registry's region. Only EKS
  does; ECS uses the aws CLI's configuration.
```

Separate files never conflict, so any number of pull requests can be open at once, and none of
them touches the version. CI runs [`bh changelog check`](/reference/bh/changelog/check/) on every
pull request into `development`: it fails if the pull request adds no change file, or if one isn't
in that format. A change users won't notice (a typo, CI) skips the file with the `no changelog`
label. `changes/README.md` has the format for contributors.

## Where the version shows

| Where | Example |
| --- | --- |
| `bh --version` | `bh version 0.1.0 alpha (build 1dfb4b8, 2026-12-01)` |
| Docs site, foot of the sidebar | `bh 0.1.0 alpha (build 1dfb4b8, 2026-12-01)`, linking to the changelog |

The build part comes from the commit the binary was built from. Go records it automatically, so
there's nothing to stamp:

| How it was built | Build shown |
| --- | --- |
| `make build` / `go build` in a checkout | The commit, plus `-dirty` if there were uncommitted changes |
| `go install …/cmd/bh@v0.1.1` or `@latest` (newest tag) | The release tag, e.g. `release v0.1.1` |
| `go install …/cmd/bh@master` (untagged commit) | The commit |
| `go run ./cmd/bh` | `dev build` (Go doesn't record the commit for `go run`) |
| The deployed docs site | The deployed commit, passed in by the workflow (`-asset-version`, `-build-date`) |

v0.1.0 itself predates the release-tag label, so a `go install …@v0.1.0` binary says `dev build`.

## Branches

```text
feature/<topic>  →  development  →  master
   your work          checks only       checks, then deploys the docs
```

- Work happens on `feature/<topic>` branches cut from `development`.
- Merging into `development` runs the checks (`gofmt`, `go vet`, `go test ./...`) but deploys
  nothing.
- Merging `development` into `master` is a release. The checks run again, including the
  [version gate](#the-version-gate). Then the docs site is published to
  [build-docs.concatn8.com](https://build-docs.concatn8.com) and the commit is tagged.
- Pull requests into either branch run the checks. A pull request into `development` also needs a
  [change file](#change-files); the one from `development` into `master` is
  [prepared as the release](#cutting-a-release).

## Cutting a release

1. Open a pull request from `development` into `master`. Its **title** becomes the changelog
   entry's title (a leading `Release:` is dropped) and the first paragraph of its **description**
   the entry's summary. Add the `minor` label for a [milestone](#milestones). If only changes without change
   files are waiting (CI, upkeep), add the `maintenance` label: the release gets a stock "no
   user-facing changes" entry instead of failing with "nothing to release".
2. The **Prepare release** workflow (`.github/workflows/release.yml`) runs
   [`bh changelog release`](/reference/bh/changelog/release/): it bumps the patch number in
   `internal/version/version.go`, writes the change files into a new `CHANGELOG.md` entry, deletes
   them, and pushes that as a `Release x.y.z` commit to `development`, which updates the pull
   request, and comments on the pull request with the entry and the change files it took. Then it
   runs the checks and the [version gate](#the-version-gate) on that commit.
3. Review the entry in the pull request, and edit its wording in `CHANGELOG.md` on `development`
   if it needs it. Retitling the pull request after this doesn't change the entry (the change files
   are gone by then), so fix the heading by hand. If more change files reach `development` while
   the pull request is open, the next run adds them to the same entry (the version doesn't move
   again) and posts a new comment, "Release x.y.z grew", listing them. Read it before merging: the
   release now ships more than when you last reviewed it.
4. Merge the pull request.
5. Watch the **Check, deploy docs and tag release** workflow in the Actions tab. When it's green:
   - the `tag` job has pushed `v<version>`;
   - the sidebar of the live site shows the new version.

There's no manual tagging step.

## Tags and installing

Every release is tagged `v<version>` on its `master` commit. The tag is annotated, made by
`github-actions[bot]`, and never moved or deleted. Its message carries the changelog title.

```sh
go install github.com/ccn8-caleb/build-helpers/cmd/bh@latest    # newest release
go install github.com/ccn8-caleb/build-helpers/cmd/bh@v0.1.0    # a specific release
go install github.com/ccn8-caleb/build-helpers/cmd/bh@master    # unreleased work on master
```

Once a module has tags, Go's `@latest` means *the newest tag*, not the newest commit. Because every
push to `master` is tagged, the two are always the same here.

### How tagging works

[`bh changelog tag`](../helpers/changelog.md#tag-a-release) reads `Version` from
`internal/version/version.go`, and the workflows run it twice:

| When | Command | What it does |
| --- | --- | --- |
| `check` job, on pushes to `master`; Prepare release, on its release commit | `bh changelog tag --check <commit>` | Fails if `v<Version>` already tags a different commit. This is the version gate |
| `tag` job, after `check` passes on a push to `master` | `bh changelog tag <commit> --name bh` | Creates the annotated tag and pushes it |

Both run bh from the commit being released (`go run ./cmd/bh`), so a release tags itself with its
own code.

The `tag` job runs alongside the docs deploy rather than after it, so a Pages problem can't hold up a
release. It's the only job with write access to the repository (`contents: write`).

Both commands are safe to re-run: if the tag already points at the commit, they do nothing. If the
`tag` job fails, for example because of a GitHub hiccup, use *Re-run failed jobs*.

### The version gate

If something reaches `master` with a version that's already released, the `check` job fails
before anything is deployed or tagged:

```text
bh changelog tag: v0.1.1 was already released on 6b1d2dd: every release needs a new version (bh changelog release prepares it)
```

`master` and `@latest` therefore can't drift apart. It only fails when a release wasn't prepared,
for example a change merged into `master` from a branch other than `development`.

A push made with a workflow's own token starts no other workflows, so the Prepare release workflow
checks its release commit itself, and `docs.yml` checks it again when it reaches `master`. If its
push fails because someone pushed to `development` at the same moment, re-run the workflow.

### Hotfixes

The Prepare release workflow only prepares pull requests from `development`. The usual way to ship a
fix fast is still a pull request into `development` (with its change file) and then the release pull
request. If a fix has to go straight to `master` from its own branch, prepare it on that branch:

```sh
go run ./cmd/bh changelog release --version-file internal/version/version.go --title "Fix …"
git commit -am "Release x.y.z"
```

Then merge `master` back into `development`, so the version and entry are there for the next
release.

New tags reach the Go module proxy (`proxy.golang.org`) within minutes. If the proxy briefly
reports a new version as `not found`, it cached a failed fetch; that clears on its own, usually
within 30 minutes. In the meantime,
`GOPROXY=direct GONOSUMDB=github.com/ccn8-caleb/build-helpers go install …@v0.1.1` fetches straight
from GitHub.
