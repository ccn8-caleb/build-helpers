### Changed

- **`bh terraform validate-all` runs on `bh run`'s runner.** Each directory's line has its
  duration, and a failure the exit code of the command that failed. `--report FILE` (or
  `BH_REPORT`) records every `init` and `validate` in `bh run`'s report format. In CI, terraform
  gets `TF_IN_AUTOMATION=1` and `TF_INPUT=0`. What it checks and how it exits are unchanged.
