### Fixed

- **Scaling a Container App to 0 no longer reports success while it keeps running.** In multiple-revision
  mode the new count only applies to the latest revision, so others, such as the one the traffic is pinned to,
  kept running and costing money. `bh aca scale --min-replicas 0` and `bh release cleanup` now fail in that
  case, name those revisions and print the commands that stop them.
