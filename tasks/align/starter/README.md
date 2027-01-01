# What our repositories have in common

`bh align check` compares our repositories with the rules here. Each rule in `rules.json` links to
the section that explains it, so change the section and the rule together.

- `projects.json`: the repositories the rules cover, in suites, and the ones left out with the
  reason. Give each a `profile`, which decides its rules, and turn a rule off for one project with
  `"except": {"rule-id": "The reason."}`.
- `rules.json`: what's checked. The kinds of check are listed at
  https://build-docs.concatn8.com/helpers/align/#kinds-of-check.

## Default branch

`{{.Branch}}` is every repository's default branch, so clones and pull requests start from it.

## README

Every repository has a `README.md` that says what it is and how to use it.

## Workflow permissions

GitHub Actions workflows start with read-only access. Only a job that has to write gets write
access, and only to what it writes.
