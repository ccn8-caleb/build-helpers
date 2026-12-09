### Changed

- **`bh aca` fails a bad image or a crashing container at once.** While waiting, `deploy`, `wait`
  and `scale` (above 0) read the revision's replicas and print each container problem as it
  appears. A replica that can't pull its image or keeps crashing (`ImagePullBackOff`,
  `CrashLoopBackOff` and the other reasons the Kubernetes wait treats as fatal) fails the wait
  then, instead of when Azure marks the revision `ActivationFailed` about 10 minutes later.
  `--fail-fast=false` keeps waiting for Azure's verdict. `bh release` on Container Apps fails fast
  too: in the real-cloud run a missing image and a crashing container each failed within a minute,
  and the Container Apps tests took 4 minutes instead of 23.

### Fixed

- **`bh aca` system logs.** A message with a line break no longer prints a stray `.` line, and
  `az`'s own entries ("Connecting to the events collector...") are no longer shown as the
  revision's.
