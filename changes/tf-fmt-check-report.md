### Changed

- **`bh terraform fmt-check` runs on `bh run`'s runner,** as `validate-all` and `test-all` do. Its
  line has the duration and, on failure, terraform's exit code; `--report FILE` (or `BH_REPORT`)
  records the run. In CI, terraform gets `TF_IN_AUTOMATION=1` and `TF_INPUT=0`.

### Fixed

- **`bh terraform fmt-check` without terraform** said files needed formatting. It now says
  terraform isn't on the `PATH`.
