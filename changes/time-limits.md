### Fixed

- **`--timeout` now stops `az`.** In a pipeline, `bh` stopped only the script that `az` is, then waited for
  the program behind it however long that took, so a hanging `az` hung the job. It now stops everything a
  tool started, and the error says that the time ran out.
- **Scaling a Container App while Azure is still updating it.** `bh aca scale`, `bh release cleanup` and a
  failed canary could see the old replica count, report "already 0", and leave the app running at 1 when
  the update finished. They now wait for the update first, as do `bh aca deploy` and `bh aca wait`.
