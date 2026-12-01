# Releasing

`bh` follows the same versioning and branch flow as the other concatn8 projects (Kanji Nexus,
Avalon, Shaberi, Reibun). One addition: because `bh` is installed with `go install`, every
release is also tagged in git (`v0.1.0`, `v0.1.1`, …), so any earlier version stays installable.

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

v0.1.0 itself predates the release-tag label, so a `go install …@v0.1.0` binary says `dev build`.
| The deployed docs site | The deployed commit, passed in by the workflow (`-asset-version`, `-build-date`) |

## Branches

```text
feature/<topic>  →  development  →  master
   your work          checks only       checks, then deploys the docs
```

- Work happens on `feature/<topic>` branches cut from `development`.
- Merging into `development` runs the checks (`gofmt`, `go vet`, `go test ./...`) but deploys
  nothing.
- Merging `development` into `master` is a release: the checks run again and the docs site is
  published to [build-docs.concatn8.com](https://build-docs.concatn8.com).
- Pull requests into either branch run the checks only.

## Cutting a release

1. On `development`, bump `Version` in `internal/version/version.go`, usually by one patch.
2. Add the `## [x.y.z] — date — title` entry at the top of `CHANGELOG.md`.
3. Run `make check`.
4. Merge `development` into `master` and push. Watch the **Check and deploy docs** workflow in the
   Actions tab, then confirm the sidebar of the live site shows the new version.
5. Tag the release commit on `master` and push the tag:

    ```sh
    git tag -a v0.1.1 -m "bh 0.1.1 alpha"
    git push origin v0.1.1
    ```

## Tags and installing

Every release is tagged `v<version>` on its `master` commit (annotated, never moved or deleted).

```sh
go install github.com/ccn8-caleb/build-helpers/cmd/bh@latest    # newest release
go install github.com/ccn8-caleb/build-helpers/cmd/bh@v0.1.0    # a specific release
go install github.com/ccn8-caleb/build-helpers/cmd/bh@master    # unreleased work on master
```

> **Tag every release.** Once a module has tags, `@latest` means *the newest tag*, not the newest
> commit. A release merged to `master` but left untagged isn't what `go install …@latest` installs.

New tags reach the Go module proxy (`proxy.golang.org`) within minutes. If the proxy briefly
reports a new version as `not found`, it cached a failed fetch; that clears on its own, usually
within 30 minutes. In the meantime,
`GOPROXY=direct GONOSUMDB=github.com/ccn8-caleb/build-helpers go install …@v0.1.1` fetches straight
from GitHub.
