### Added

- **`bh k8s job-run FILE`:** creates the Job in a manifest and waits until it completes or fails,
  for smoke tests and migrations. Unlike `kubectl wait`, it fails as soon as the Job fails, prints
  each failed pod's exit codes and the failed pods' last log lines, and with `--fail-fast` stops at
  a pod that can't pull its image. A fixed-name Job replaces the previous run; the succeeded pod's
  logs go to stdout.
