### Fixed

- **A Container Apps image that Azure rejects no longer blocks the app.** Azure refuses some images while
  it updates an app, such as one in a registry the app can't pull from. It then rejected every later
  update too, so a failed `bh release` canary couldn't be scaled back to 0. `bh aca deploy` and
  `bh release deploy` now put the previous image and minimum replica count back before they report the
  error (#48).
