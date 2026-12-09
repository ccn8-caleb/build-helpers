### Fixed

- **`bh aca deploy` no longer leaves an app stuck after Azure rejects its image.** Azure checks some
  images while it updates the app, for example one in a registry the app can't pull from. When it
  rejects one, it leaves the app `Failed` with that image and rejects every later update, including
  the scale-down of a failed `bh release` canary. `deploy` now puts the previous image (and the
  minimum replica count) back before it reports the error, so the app takes updates again (#48).
