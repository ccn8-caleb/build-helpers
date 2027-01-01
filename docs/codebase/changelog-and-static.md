# Changelogs and static sites

Two groups that work on a project's own files. What the commands do is in
[Changelog helpers](../helpers/changelog.md) and [Static site helpers](../helpers/static.md).

## tasks/changelog

Release notes are written as one small file per change, and joined into a changelog entry at release.
One file holds the text handling, and the other the commands that touch files and git.

### `tasks/changelog/changelog.go`

After the group's `Command`, nearly everything works on strings:

- **Change files.** [`ParseFragment`](/code/tasks/changelog/#func-parsefragment) reads one into a
  [`Fragment`](/code/tasks/changelog/#type-fragment), a list of items per section, and is strict:
  a wrong heading, or text outside a list, is an error with its line number. `Merge` joins two, and
  `Markdown` writes one out with the sections in a fixed order.
  [`ReadFragments`](/code/tasks/changelog/#func-readfragments) does this for a directory, using
  `fragmentFiles` and `isFragment` to find the files. `Maintenance` is the stock text for a release
  with none.
- **Versions.** `versionPatterns` are the three kinds of version file `bh` reads: Go, JavaScript, and
  a file holding only the version. [`ReadVersion`](/code/tasks/changelog/#func-readversion) wants
  exactly one match, so an ambiguous file is an error. `SetVersion` replaces it, and
  [`NextVersion`](/code/tasks/changelog/#func-nextversion) adds one to the patch or minor number. To
  support another kind of file, add a pattern with three groups: before, version, after.
- **The entry.** [`Insert`](/code/tasks/changelog/#func-insert) adds an
  [`Entry`](/code/tasks/changelog/#type-entry) above the newest one. If there's already an entry for
  that version it isn't released yet, so `grow` adds the new items to its sections and keeps its heading
  and summary. `Title` cleans up a pull request's title.

### `tasks/changelog/commands.go`

- **`checkCmd`** parses every change file. With `--base` it also asks git whether the branch adds or
  changes one (`addedFragments`).
- **`releaseCmd`** collects its options and calls `release`, which:
    1. reads the change files and the current version
    2. asks whether that version is released (`isReleased`): by its git tag, or by another branch's
       version file
    3. stops if there's nothing to do. That's a failure if the version is already released, unless
       `--allow-empty` is set
    4. bumps the version if it's released, and keeps it if not
    5. works out the new changelog text, and only then writes the version file and the changelog, and
       deletes the change files. So bad input changes nothing
- **`tagCmd`** tags a release. `planTag` reads the version and looks for its tag on `origin`, not
  locally, since that's the copy that counts. The tag may be there already on this commit (nothing to
  do), be on another commit (a failure: the version wasn't bumped), or not exist. `createTag` then
  writes an annotated tag, titled from the changelog, and pushes it. It never moves a tag.
- `files` and `releaseOptions` hold the flags. `hasEntry` looks for a version's entry, and
  `stagePattern` finds `alpha` for the tag's message.

### Tests

`tasks/changelog/changelog_test.go` covers the text handling, and `tasks/changelog/command_test.go` the
commands against a fake `git`.

## tasks/static

`tasks/static/static.go` is the group's `Command`.

### `tasks/static/stamp.go`

[`Stamp`](/code/tasks/static/#func-stamp) prepares a copy of a static web app for deployment. It edits
the files in place, in three parts marked by comments in the code:

1. **Versioned addresses.** Each reference to a CSS or JavaScript file gets `?v=<build>`, in pages and
   in module imports. Then it searches again for any it missed (`grep`), and fails if one is left.
2. **The build.** The commit and date go into the version file, and a `<meta>` line with the version
   into each page, after its charset line.
3. **The service worker.** `sw.js` gets the build as its version, and the list of every file to store
   for offline use, from `precacheList`.

It finds what to change with the patterns at the top of the file. They match placeholders such as
`const BUILD = 'dev'`, so a file laid out differently, or a copy that's already stamped, is an
error rather than being half done. One line is optional: a version file without `BUILD_DATE` is
accepted. The copy may already be changed when it fails, so stamp a copy you
can throw away.

[`StampOptions`](/code/tasks/static/#type-stampoptions) has the settings, and
[`StampResult`](/code/tasks/static/#type-stampresult) what was done. `rewrite` edits one file,
`countRefs` counts the versioned references for the result, `rel` makes paths relative to the site, and
`stampCmd` and `completeSiteDir` are the command and its completion.

### `tasks/static/versioncheck.go`

[`CheckVersion`](/code/tasks/static/#func-checkversion) reads the app's version, and fails if
`CHANGELOG.md` has no entry for it.

### Tests

`tasks/static/static_test.go` stamps a small site and checks each way it can fail, and
`tasks/static/command_test.go` runs the commands.
