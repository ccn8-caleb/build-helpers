### Added

- **`bh changelog`.** `check` makes sure every pull request adds a change file to `changes/`, and
  `release` turns those files into the next version and its `CHANGELOG.md` entry. It reads a Go
  `const Version` or a JavaScript `APP_VERSION`, tells released versions from git tags or, for
  sites without tags, from another branch, and with `--allow-empty` makes a maintenance release
  when there are no change files.

### Changed

- **Releases no longer need a version-bump pull request.** Each pull request describes itself in a
  change file instead of editing the version or the changelog, so pull requests don't conflict.
  Opening the pull request from `development` into `master` prepares the release: the Prepare
  release workflow bumps the version, writes the changelog entry and checks the result.
