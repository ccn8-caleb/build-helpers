# Releasing

`bh` follows the same versioning and branch flow as the other concatn8 projects (Kanji Nexus,
Avalon, Shaberi, Reibun).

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
| `go install github.com/ccn8-caleb/build-helpers/cmd/bh@latest` | The commit `@latest` resolved to |
| `go run ./cmd/bh` | `dev build` (Go doesn't record the commit for `go run`) |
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

Releases aren't tagged in git, the same as the other concatn8 projects. `go install …@latest`
installs the newest commit on `master`, and `bh --version` reports both the version and that
commit.
