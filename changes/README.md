# Change files

Every pull request into `development` adds a file here describing its change for the person using
`bh`. Name it after the change (`region-help.md`), and use the sections of a changelog entry:

```markdown
### Fixed

- **`bh release --region` help.** It said ECS deploys default to the registry's region. Only EKS
  does; ECS uses the aws CLI's configuration.
```

The sections are `### Added`, `### Changed`, `### Deprecated`, `### Removed`, `### Fixed` and
`### Security`, each with list items; nothing goes before the first heading.

Don't bump the version or add a `CHANGELOG.md` entry yourself. When the release pull request from `development`
into `master` opens, the Prepare release workflow runs `bh changelog release`: it bumps the version,
writes these files into the new `CHANGELOG.md` entry and deletes them. A pull request users won't
notice (a typo, CI) can skip the file with the `no changelog` label; if a release has nothing
else, the `maintenance` label on the release pull request releases it anyway. Details:
[Releasing](../docs/development/releasing.md).
