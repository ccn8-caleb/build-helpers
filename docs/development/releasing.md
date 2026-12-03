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
- **The minor number only moves for a milestone** that's called out on purpose (0.2.0).
- **The 0.x series is alpha** (`Stage`): commands, flags and output may still change between
  releases. At 1.0, `Stage` is cleared and the usual semver promise applies: breaking changes
  need a major bump.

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
- Pull requests into either branch run the checks only. A pull request into `master` also runs the
  version gate, so a missing bump shows up before merging.

## Cutting a release

1. On `development`, bump `Version` in `internal/version/version.go`, usually by one patch.
2. Add the `## [x.y.z] — date — title` entry at the top of `CHANGELOG.md`.
3. Run `make check`, and `tools/release-tag.sh check` to confirm the version is unreleased.
4. Merge `development` into `master` and push.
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

`tools/release-tag.sh` reads `Version` from `internal/version/version.go`, and the workflow runs it
twice:

| When | Command | What it does |
| --- | --- | --- |
| `check` job, on pushes and pull requests to `master` | `tools/release-tag.sh check <commit>` | Fails if `v<Version>` already tags a different commit. This is the version gate |
| `tag` job, after `check` passes on a push to `master` | `tools/release-tag.sh create <commit>` | Creates the annotated tag and pushes it |

The `tag` job runs alongside the docs deploy rather than after it, so a Pages problem can't hold up a
release. It's the only job with write access to the repository (`contents: write`).

Both commands are safe to re-run: if the tag already points at the commit, they do nothing. If the
`tag` job fails, for example because of a GitHub hiccup, use *Re-run failed jobs*.

### The version gate

If something reaches `master` without a version bump, the `check` job fails before anything is
deployed or tagged:

```text
v0.1.1 was already released on 6b1d2dd. Every change to master is a release: bump Version in
internal/version/version.go and add a CHANGELOG.md entry (docs/development/releasing.md).
```

`master` and `@latest` therefore can't drift apart. To fix it, bump the version and add the
changelog entry on `development`, then merge again.

New tags reach the Go module proxy (`proxy.golang.org`) within minutes. If the proxy briefly
reports a new version as `not found`, it cached a failed fetch; that clears on its own, usually
within 30 minutes. In the meantime,
`GOPROXY=direct GONOSUMDB=github.com/ccn8-caleb/build-helpers go install …@v0.1.1` fetches straight
from GitHub.
