### Added

- **The log and the report say when a job died under `bh run`.** In CI, a command's output is shown as it comes once
  it has run for 30 seconds or written 1 MB, so what it wrote isn't lost with bh. When a program was killed because
  the job ran out of memory, bh says so. And a report has each command from the moment it starts: one that bh
  didn't see end stays `unfinished`, which `bh report summary` shows in a later step. See [Output](https://build-docs.concatn8.com/helpers/run/#output).
- **bh notices a cancelled GitHub job without `exec`.** GitHub signals only the step's shell. bh now sees that the
  shell is gone, and gives the command time to stop safely. See [On
  GitHub](https://build-docs.concatn8.com/helpers/run/#on-github).

### Fixed

- **A cancelled GitLab job could still break a `terraform apply`.** GitLab signals every process in the job, and bh
  then sent the command a second signal, at which terraform quits without saving. bh now leaves it to GitLab's.
