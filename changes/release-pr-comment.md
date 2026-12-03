### Changed

- **Release pull requests show what was prepared.** Each time the Prepare release workflow writes
  or grows the changelog entry, it comments on the release pull request with the entry and the
  change files it took. Change files merged after the release was prepared still join it, but now
  as a "Release x.y.z grew" comment, so a release can't silently ship more than was reviewed.
