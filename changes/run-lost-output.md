### Fixed

- **`bh run` no longer loses output in CI.** When a command wrote a lot to stdout and stderr at the same
  time, some lines could be missing from the log or broken, and the two could be out of order. Now every line
  is there, in the order it was written. The summary on the status line could be wrong for the same reason.
  This also goes for the `bh terraform` commands that run on it: `fmt-check`, `validate-all` and `test-all`.
