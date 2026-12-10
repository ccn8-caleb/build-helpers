### Changed

- **`bh terraform test-all` runs on `bh run`'s runner,** as `validate-all` does. Each directory's
  line has its duration and terraform's full counts, failures included (`FAILED (exit 1) in 2.0s
  (2 passed, 1 failed)`), and `--report FILE` (or `BH_REPORT`) records every `init` and `test`,
  the counts in the `test` record. In CI, terraform gets `TF_IN_AUTOMATION=1` and `TF_INPUT=0`.
  What it runs and how it exits are unchanged.
