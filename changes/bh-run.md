### Added

- **`bh run -- COMMAND`.** Runs any command unchanged (arguments, environment, stdin, exit code)
  and adds a status line with its duration and the tool's summary (terraform test, plan, apply).
  `--each PATTERN` runs it in every matching directory and fails if any failed; `--report FILE`
  (or `BH_REPORT`) adds a JSON record of each run; in CI, terraform and tofu get
  `TF_IN_AUTOMATION=1` and `TF_INPUT=0` (decision 004). `terraform plan -detailed-exitcode`'s
  exit 2 shows as changes, not a failure; a signal is reported as a shell does (exit 143,
  SIGTERM). Records share a `run_id` per run, name the bh build, and keep the values of flags
  known to be safe (`-chdir`, `-filter`, kubectl's `-n`) while leaving out any value that may be
  a secret.
