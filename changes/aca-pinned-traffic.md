### Fixed

- **`bh aca deploy` no longer reports success when nobody gets the new version.** If an app in
  multiple-revision mode has its traffic pinned to older revisions, the deploy now fails before changing
  anything and shows the command that sends traffic to the latest revision. `bh release deploy` does the
  same. With traffic split between revisions, it says what share the new one gets.

### Added

- **`bh aca deploy --allow-no-traffic`** deploys to such an app on purpose, to try a revision before you move
  the traffic to it. It prints a warning about what to look out for, which
  `BH_HIDE_NO_TRAFFIC_WARNING=true` hides for good.
