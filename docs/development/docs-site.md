# Docs site

This site is served by a small Go program in the repository, `cmd/docs`. It runs locally as a
live preview while you work, and every push to `master` publishes it to
**[build-docs.concatn8.com](https://build-docs.concatn8.com)**.

## Running it

```sh
make docs                      # same as: go run ./cmd/docs
# open http://localhost:6060
```

Run it from the repository root. Flags: `-addr` (default `localhost:6060`), `-dir` (default `docs`),
`-watch=false` to disable rebuilding on code changes, and `-export DIR` to write static files
instead of serving (see [Deployment](#deployment)).

Besides the pages in `docs/`, the site renders the repository's `CHANGELOG.md` as
[Changelog](/changelog/), and the foot of the sidebar shows the current version and build.

Leave it running while you work: open pages reload by themselves when anything changes.

## How it stays current

| Content | Comes from | Updates when |
| --- | --- | --- |
| Guides, "how it works" and "inside the code" pages | Markdown files in `docs/` | On save: files are re-read on every request |
| [Command reference](/reference/bh/) | The live Cobra command tree (`internal/app`) | When Go code or the layout changes: the server rebuilds and restarts itself |
| [Code reference](/code/) | The Go packages' source and doc comments (`go/doc`) | The same way. See [Code reference](code-reference.md) |

**Rebuilding on code changes.** Once a second, the server checks the size and modification time
of every `.go` file, the embedded layout and assets in `cmd/docs/` (`.html`, `.css`, `.svg`, `.woff2`),
and `go.mod` and `go.sum`.
The top-level `docs/` and `bin/` directories are skipped. When something changes, it runs
`go build ./cmd/docs` into `~/.cache/build-helpers-docs/` and replaces itself with the new binary,
keeping the same flags and port. If the build fails, the previous version keeps serving and every
page shows the compiler errors in a red banner until the code builds again.

**Live reload.** Each page polls `/_reload` every second. The token it returns changes when the
server restarts, a file in `docs/` changes, or the build status changes, and the page reloads when
it does.

**Command reference pages** are generated from each command's `Use`, `Short`, `Long`, `Aliases`,
`Example`, flags and subcommands. There are no generated files to commit or forget to regenerate.
Hidden commands (`__complete`) and `help` are left out.

## Look and feel

The site uses the visual style of Kanji Nexus (`site/css/base.css` in that project): the same slate
and blue colour tokens for light and dark mode, the bundled Inter typeface for Latin text, and its
menu, button, table and callout styles. The header brand is drawn as the end of a powerline
prompt (agnoster style): the mark and `build-helpers`, then `/docs`, in Concatn8's ink, paper and green
(`.powerline` in `site.css`). The light/dark toggle in the header is remembered
per browser; until it's used, the site follows the OS setting.

| File | Contents |
| --- | --- |
| `cmd/docs/layout.html` | Page skeleton: header, sidebar, theme toggle, phone drawer, live reload |
| `cmd/docs/assets/site.css` | All styles. Colours are CSS variables at the top: light in `:root`, dark in `[data-theme='dark']` |
| `cmd/docs/assets/badge.svg` | The favicon. The mark is three chevron-shaped pipeline stages, the last one passing in Concatn8 green (`#84cc16`), on Concatn8 ink. The same mark is inlined in the header in `layout.html` |
| `cmd/docs/assets/inter-latin.woff2` | Inter, Latin subset, copied from Kanji Nexus. Licensed under the SIL OFL (`inter-LICENSE.txt`, served next to it) |

To follow future Kanji Nexus style changes, copy the changed tokens or rules into `site.css`.

## Writing pages

- Every `.md` file under `docs/` is a page. `docs/a/b.md` is served at `/a/b/`, and
  `docs/a/index.md` at `/a/`. Every URL ends in `/`, so the static export can store each page as
  `<url>/index.html`.
- The first `# Heading` is the page's title in the sidebar.
- Top-level pages come first in the sidebar, then sections (subdirectories) in the order set by
  `sectionOrder` in `cmd/docs/site.go`, with titles from `sectionTitles`. Pages within a section are
  sorted by file name. The sections in `openSections` start unfolded; the others unfold when you're on
  one of their pages.
- **The lesson,** [Get started](../get-started.md), is run by a test, so its blocks have a fixed form: `sh`
  for what the reader pastes, then `text` for exactly what it prints. Times may differ. Nothing in it
  may need a cloud account or a tool other than Go.
- **The front page** sends readers to a page by what they want to do. When you add a guide, add its
  row there.
- **Linking to other pages:** use relative links to the `.md` file, e.g.
  `[Terraform](../helpers/terraform.md#plan-summaries)`. They work on GitHub, and on the site
  they're rewritten to absolute URLs (`/helpers/terraform/#plan-summaries`).
- **Linking to the command reference:** use `/reference/bh/<group>/<command>/`, e.g.
  `/reference/bh/terraform/plan-summary/`.
- Headings get automatic anchors: `## Plan summaries` becomes `#plan-summaries`.
- Markdown is GitHub-flavoured: tables, task lists and strikethrough work. A `> ` block quote
  renders as a highlighted callout.
- Images and other files placed in `docs/` are served at their path.

## Deployment

`.github/workflows/docs.yml` publishes the site with GitHub Pages, set up the same way as Kanji
Nexus:

| Trigger | What runs |
| --- | --- |
| Pull request into `master` or `development` | **check**: `gofmt`, `go vet`, `go test ./...` (and the version gate when targeting `master`) |
| Push to `development` | **check** only |
| Push to `master` (or a manual run on `master`) | **check** (including the [version gate](releasing.md#the-version-gate)), then **build** → **deploy** the site to Pages, and **tag** the release |

**The check job's report.** The check job builds `bh` from the commit being checked and runs the
checks through [`bh run`](../helpers/run.md), so each one's result and duration is in a
[report](../helpers/report.md). The run's summary page shows it, and it's kept for 30 days as the
`bh-report-check` artifact, which Kintsugi reads into its Pipelines page.

**Export.** The build job runs:

```sh
go run ./cmd/docs -export _site -cname build-docs.concatn8.com \
  -asset-version "${GITHUB_SHA::12}" -build-date "$(git log -1 --format=%cs)"
```

This writes every page and reference page as `<url>/index.html`, plus `404.html`, the assets under
`_assets/`, any non-Markdown files from `docs/`, a `CNAME` file and `.nojekyll`, which stops Pages
from hiding the `_assets/` folder. Exported pages leave out the dev-server extras (live reload,
build-error banner). Asset URLs carry the commit SHA (`site.css?v=<sha>`), so Cloudflare and
browsers never mix files from two deploys. The same SHA and the commit date are shown as the build
in the sidebar, since `go run` can't read them itself. To preview an export locally:

```sh
go run ./cmd/docs -export /tmp/site && python3 -m http.server -d /tmp/site 8000
```

**Hosting.**

- **Pages:** the repository's Pages source is "GitHub Actions", with the custom domain
  `build-docs.concatn8.com` set in *Settings → Pages*. That setting is what counts for Actions
  deployments; the exported `CNAME` file just keeps the export self-describing.
- **DNS:** `concatn8.com` is on Cloudflare. `build-docs` is a `CNAME` record pointing to
  `ccn8-caleb.github.io`, like `kanjinexus`.

**If a deploy fails:**

- If **check** failed, fix the code. The run's log shows which test or file.
- If **deploy** failed to find the artifact, use *Re-run failed jobs*. That retries only the
  deploy, without rebuilding.

## Checks

`go test ./cmd/docs` covers both ways the site is served, and the lesson:

- **Dev server:** every page and reference page renders.
- **The lesson:** every command on [Get started](../get-started.md) is run, and must print what the page
  shows.
- **Static export:** the site is exported and checked the way a static host serves it. Every
  internal link, stylesheet, font and image must be an actual file, with no redirects, and every
  `#anchor` must exist on its target page.

Renaming a command or a heading without updating the links that point to it fails the tests, and
so does the deploy, because the workflow runs the tests first.
