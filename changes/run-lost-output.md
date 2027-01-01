### Fixed

- **`bh run` no longer loses output.** In CI, when a command wrote a lot to stdout and stderr at the same
  time, lines could be missing from the log, broken or out of order, and the summary on the status line could be
  wrong. With `-v`, a line could end up inside another. And when another program had made the log non-blocking, as
  Node.js does, most of a long output could be missing. This also goes for the `bh terraform` commands that run
  on it: `fmt-check`, `validate-all` and `test-all`.
- **Stopping `bh run` no longer kills the command at once.** Ctrl-C or a cancelled job could leave `terraform apply`
  without its state saved and with its lock held. bh now tells the command to stop and waits for as long as it
  writes output. It ends a command that has been silent for a minute, or for `--grace`. See [Stopping a
  command](https://build-docs.concatn8.com/helpers/run/#stopping-a-command).
