### Fixed

- **Setting up OpenBao for the real-cloud tests.** The guide needed a tool that is no longer in
  Kintsugi's public repository. It now uses OpenBao's own `bao` commands, which work with any OpenBao
  server, and compares OpenBao with your own `aws` and `az` sign-ins. `baoenv`'s error messages no
  longer point to the old tool either.
