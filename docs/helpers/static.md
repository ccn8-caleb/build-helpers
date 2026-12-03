# Static site helpers

`bh static` (alias `web`) prepares a static, no-build PWA for deployment and checks its
version is released properly. It replaces the `tools/stamp-deploy.sh` script the concatn8 apps
used to carry. Source: `tasks/static/`.

## Stamp a build

[`bh static stamp SITE_DIR BUILD`](/reference/bh/static/stamp/) rewrites `SITE_DIR` in place,
so run it on CI's checkout just before uploading, never on your working tree.

```sh
bh static stamp site "${GITHUB_SHA::12}"
bh static stamp site "${GITHUB_SHA::12}" -x dict -x kuromoji --version-ext js,css,webmanifest,json
```

**Why:** browsers and CDNs cache each file separately. Without a version in every URL, a visitor
can get `app.js` from today's deploy and `util.js` from yesterday's. Giving every URL
`?v=BUILD` makes each deploy a separate set of files, and the service worker precaches exactly
that set, so the app works offline.

**How it works**

1. **Versioned URLs.** In every `*.html` at the top of `SITE_DIR`, `href`/`src` references to
   `css/*.css` and `js/*.js` and the `manifest.webmanifest` link get `?v=BUILD`. Under `js/`,
   every relative import (`from './x.js'`, `import './x.js'`, `import('./x.js')`, single or
   double quotes) gets it too. If any page asset or relative import is still unversioned
   afterwards, the command fails and lists them.
2. **Build stamp.** The version file (`--version-file`, default `js/core/version.js`) must hold
   `export const APP_VERSION = '…';`, `export const BUILD = 'dev';` and
   `export const BUILD_DATE = '';`. `BUILD` and today's date (UTC) are written in, and every page
   gets `<meta name="app-version" content="APP_VERSION+BUILD">` on the line after
   `<meta charset="UTF-8">`, at the same indent. `curl -s <site> | grep app-version` then tells
   you what is live.
3. **Service worker.** `sw.js` must hold `const VERSION = 'dev';` and `const PRECACHE = [];`.
   `VERSION` becomes `BUILD`, and `PRECACHE` becomes every file in the site, sorted, except
   `sw.js`, `CNAME` and anything under `--exclude` (repeatable; a directory or file relative to
   `SITE_DIR`). Files whose extension is in `--version-ext` (default `js,css,webmanifest`) are
   listed with `?v=BUILD`, matching how pages request them.

`BUILD` may contain letters, digits, `.`, `_` and `-`. On success it prints one line:

```text
stamped 0.2.10+abc123def456: 187 versioned references, 75 files precached
```

It exits `1` if a file it needs is missing or a line it stamps isn't there (so a half-stamped
site never ships), and `2` if `SITE_DIR` isn't a directory or `BUILD` is malformed.

## Check the version has a changelog entry

[`bh static version-check`](/reference/bh/static/version-check/) reads `APP_VERSION` from
`--version-file` (default `site/js/core/version.js`; it takes no `SITE_DIR`, so the path is from
the working directory, not from the site like `stamp`'s) and fails unless `--changelog` (default
`CHANGELOG.md`) has a `## [x.y.z]` heading for it. `0.2.1` doesn't count as an entry for
`0.2.10`. It prints the version, so a workflow can reuse it:

```sh
version=$(bh static version-check)
```
