### Fixed

- **GitHub Actions examples.** In a repository without Go code, they showed a "Restore cache failed"
  warning on every run. They now turn off `setup-go`'s cache.
