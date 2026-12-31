### Added

- **Inside the code.** New pages on the docs site explain every file in the repository, section by
  section, and how the parts work together. A test fails when a file isn't described.
- **Extending and reusing the code.** A page on what another Go program can import from `bh`, how to
  mount a group in your own tool, where to add things, and what the limits are.
- **Code reference: what each file declares.** Each package's page lists its source files with their
  functions, types and variables, and every declaration now has a doc comment, unexported ones too.

### Fixed

- **`bh github comment` reference.** The published page showed this repository as the default of
  `--repo`. The default is the repository of the workflow run, from `GITHUB_REPOSITORY`.
- **`bh run` reports page.** The list of terraform flags whose values are recorded lacked `-backend`,
  `-input` and `-lock`.
