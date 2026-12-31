# The docs site

`cmd/docs` is the program that makes this site. It serves a live preview while you write, or exports
the same pages as static files. How to run and deploy it is in [Docs site](../development/docs-site.md).

Every page starts as Markdown, from one of three sources:

```text
docs/*.md                 ─┐
the command tree          ─┼─►  Markdown  ─►  goldmark  ─►  layout.html  ─►  a response or a file
the Go source's comments  ─┘
```

## The program

`cmd/docs/main.go` parses the flags, then exports the site or serves it. Before it builds the command
tree it calls `clearRunnerEnv`. `bh github comment` takes defaults from GitHub's variables, and the
site is exported in a GitHub workflow, so without this the reference would show that run's repository as
everyone's default. `listen` retries for a few seconds, since the port may still be busy just after
a restart.

## Pages

`cmd/docs/site.go` is the core:

- **Setup.** The layout and the assets are compiled into the program. `sectionOrder` and
  `sectionTitles` set the sidebar's sections, `openSections` which of them start unfolded, and
  `newSite` sets up the Markdown converter.
- **Serving.** `ServeHTTP` handles the reload token and the assets, and passes the rest to
  `serveContent`, which looks the address up among all the pages.
- **[`contents`](/code/cmd/docs/#func-site-contents)** lists every page from the three sources. It
  runs on every request, so a saved file shows at once.
- **`renderHTML`** converts a page and puts it in the layout, for the preview or for the export.
- **`pages`, `pageURL`, `sectionRank` and `titleOf`** find the Markdown files, and work out each one's
  address, place and title.
- **`nav`** builds the sidebar. The long reference sections are folded, except the one that holds the
  current page, which `navSection.add` unfolds.
- **`token`** is a hash of the page files, the server's start time and the build's state. An open page
  asks for it every second, and reloads when it changes.
- **`mdLinks`** rewrites relative links such as `../helpers/ecs.md`, so the same file works on GitHub
  and here.
- **`versionLabel` and `assetVersion`** show the build, and keep browsers from mixing two versions'
  files.

## The command reference

`cmd/docs/reference.go` turns commands into Markdown. `commands` lists the tree, `refURL` gives each
command's address, and [`commandMarkdown`](/code/cmd/docs/#func-commandmarkdown) writes its page
from its help text and flags (`flagRows`).

Help text is written for a terminal, where `<name>` and `a__b` are plain text, while Markdown would
read them as HTML and bold. `escapeProse` escapes them, `cell` does it for a table, and
`terminalTextToMarkdown` turns indented lines into code blocks.

## The code reference

`cmd/docs/code.go` documents the Go packages with the standard library's own tools:

1. `loadCode` finds the packages, and `parsePackage` parses each one. A package that doesn't parse gets
   a page with the error on it, so the rest of the site still works.
2. `codeIndexMarkdown` writes the list of packages, and
   [`codeMarkdown`](/code/cmd/docs/#func-codemarkdown) each package's page: its comment, a table of its
   files with what each declares (`filesMarkdown`), what it exports, then its internals.
3. `codeRenderer` writes the declarations. `section` puts them back into source order, since Go's tools
   sort them by name. `values`, `fn` and `decl` print them, `source` links to GitHub, and `comment`
   turns a doc comment into Markdown with its links resolved.

`headingID` gives the same anchors as goldmark, and `anchors` maps each name to its own, so links reach
the right heading. `modulePath` reads the module's name from `go.mod`.

## The export

`cmd/docs/export.go` writes every page to its own `index.html`, plus `404.html`, the assets, the
pictures in `docs/` and the files GitHub Pages needs. It refuses a directory that isn't empty, so an old
page can't be published again by accident.

## Rebuilding on changes

`cmd/docs/watch.go` makes `make docs` follow the code. Once a second it compares a fingerprint of the
sources: names, sizes and times (`goFingerprint`). On a change it builds a new binary (`rebuild`) and
replaces itself with it, on the same port. If the build fails, the old server carries on and shows the
compiler's errors on every page.

The fingerprint is passed to the new process in an environment variable. Without that, an edit made
while the build was running would be missed. `cleanOldBinaries` removes earlier builds.

## Layout and assets

| File | What it is |
| --- | --- |
| `cmd/docs/layout.html` | The page around the content: header, sidebar, theme switch, phone menu, and the live-reload script (preview only). It sets the theme before anything is drawn, so a dark page doesn't flash white |
| `cmd/docs/assets/site.css` | All the styles. The colours are variables at the top, light then dark, followed by the header, layout, sidebar, content and small screens |
| `cmd/docs/assets/badge.svg` | The icon in the browser tab |
| `cmd/docs/assets/inter-latin.woff2` | The Inter font, Latin letters only |
| `cmd/docs/assets/inter-LICENSE.txt` | Its licence, which has to be served with it |

## Tests

`cmd/docs/site_test.go` opens every page, exports the site and follows every internal link and anchor.

`cmd/docs/lesson_test.go` follows [Get started](../get-started.md) as a reader would. `lessonSteps` takes
the code blocks from the page, and `TestGetStarted` runs them in one shell with a `bh` built from the
code, then compares what's printed with what the page shows. The commands in the two pipeline files
have to pass too. `TestSidebar` checks that the lesson and the guides come first.

`cmd/docs/code_test.go` checks that everything has a doc comment, that every file is described on these
pages, and that the code pages are complete and in order.
