### Added

- **`bh report summary [FILE]`.** Prints the commands a report records (from `bh run`, `bh tf
  fmt-check`, `validate-all` and `test-all`) as a table of steps, directories, outcomes,
  durations, exit codes and tool summaries, with totals. `--format markdown` gives a heading and
  table for `bh github summary`; FILE defaults to `BH_REPORT`, and a JOB column appears when the
  records come from more than one CI job. Run it last with `if: always()` to summarise every step.
