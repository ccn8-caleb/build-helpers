# Align

`bh align` compares a set of GitHub repositories with a written policy and reports where they've
drifted from it: repository settings, rulesets, files and workflows. The policy is JSON you keep in
a repository of your own; bh holds only the kinds of check it can use. Source: `tasks/align/`.

## Check

[`bh align check [REPOSITORY...]`](/reference/bh/align/check/) reads the policy, then the
repositories through GitHub's REST API. It changes nothing.

```text
Web apps
  shop  DRIFTED  bh-version    ci.yml: BH_VERSION is v0.1.2, older than v0.2.0
  shop  DRIFTED  change-files  no changes/README.md
  blog  aligned

2 projects: 14 aligned, 2 drifted, 1 excepted, 0 unchecked
```

| Result | Meaning |
| --- | --- |
| `aligned` | Every check of the rule passed |
| `drifted` | At least one didn't; the details say what |
| `excepted` | The policy turns the rule off for this project, with a reason |
| `unchecked` | bh couldn't tell: the token isn't allowed to look, a workflow isn't valid YAML, the branch is missing. Never reported as aligned |

- **Which projects:** all of them, `--suite` for one group, or the repositories named.
- **What's shown:** only what needs attention. `--all` adds aligned and excepted rules, with the
  reasons for exceptions.
- **`--format`:** `text`, `markdown` (for [`bh github summary`](github.md)) or `json`, which always
  has every result.
- **Repositories the policy doesn't mention:** checking everything also lists the owner's
  repositories and reports any that's neither covered nor excluded. The owner can be a user or an
  organization. For a user, the token has to be theirs; for an organization, it has to see its
  private repositories, or they're missed.

### Token

`GITHUB_TOKEN` or `GH_TOKEN`, with read access to the repositories. On your machine,
`GITHUB_TOKEN=$(gh auth token) bh align check` uses the GitHub CLI's sign-in. GitHub leaves some
settings out of its answer when a token may not see them; a rule about one is then `unchecked`.

### Exit codes

`0` when everything was checked and is aligned or excepted. `1` when something has drifted or
couldn't be checked, a repository isn't in the policy, or the policy itself is wrong. `2` for bad
usage, such as a project or suite the policy doesn't have.

## Start a policy

[`bh align init --owner acme`](/reference/bh/align/init/) writes a policy to start from, to
`--policy` (default `alignment`):

| File | What's in it |
| --- | --- |
| `projects.json` | Every repository of the user or organization, in one suite with one profile, to sort from there. Archived repositories and forks start out excluded |
| `rules.json` | Three rules: the default branch, a README, and read-only workflow permissions |
| `README.md` | What each rule means. The rules link to its headings |
| `projects.schema.json`, `rules.schema.json` | JSON Schemas, so editors complete the fields and flag mistakes |

`--branch` is the branch files are read from, and the default branch expected of every repository;
left out, it's the one most of them have. `--blank` lists one example repository and doesn't need a
token. If any of the files exists, nothing is written.

bh checks the policy itself, with or without the schemas. They only help while you edit, and a
schema can't see a reference to a suite or profile that doesn't exist.

## The policy

`--policy` (default `alignment`) is a directory with two files, and any others you like. Unknown fields, references to
something that doesn't exist and exceptions without a reason are errors, all reported at once.

**`projects.json`** says which repositories are covered:

```json
{
  "owner": "acme",
  "branch": "development",
  "suites": { "web": { "name": "Web apps", "description": "What customers use." } },
  "profiles": { "app": "A deployed app with a version and a changelog." },
  "projects": {
    "shop": {
      "name": "Shop",
      "suite": "web",
      "profile": "app",
      "required-checks": ["lint"],
      "except": { "change-files": "Frozen: no more releases." }
    }
  },
  "excluded": { "old-shop": "Replaced by shop." }
}
```

`branch` is the branch files are read from. A project's `profile` decides which rules apply to it;
`version-file` and `generated-from` (another project) are optional notes, and no check uses them
yet.

**`rules.json`** says what's expected:

```json
{
  "rules": [
    {
      "id": "change-files",
      "source": "docs/conventions.md#changelog",
      "profiles": ["app"],
      "checks": [{ "kind": "file", "path": "changes/README.md" }],
      "fix": "brief"
    }
  ]
}
```

`source` is the heading where the rule is written down for people, relative to the directory the
policy is in. A heading that no longer exists is an error, so a rule can't outlive its reason.
`fix` says who can fix drift: `auto` (a tool can write it), `brief` (it has to fit the project) or
`report` (it takes judgement). It's only reported today.

### Kinds of check

| Kind | Fields | Passes when |
| --- | --- | --- |
| `repository-setting` | `setting`, `equals` | A field of the [repository](https://docs.github.com/en/rest/repos/repos#get-a-repository) has the value, such as `default_branch` |
| `branch-rules` | `branch`, `require`, optional `merge-methods` and `approvals` | The active rulesets on the branch have every [rule type](https://docs.github.com/en/rest/repos/rules#get-rules-for-a-branch) in `require`, allow no other merge methods, need no more approvals than `approvals` (default 0), and require exactly the project's `required-checks` |
| `file` | `path`, optional `contains` | The file exists and contains every string |
| `workflows-match` | `matches` | Each regular expression matches a value in some workflow. YAML comments don't count |
| `workflow-permissions` | none | Every workflow sets `permissions` without write access at the top, or sets them on every job |
| `workflow-version` | `env`, `min` | Workflows that set the variable agree on one version, at least `min`, and at least one sets it |

`workflows-match` sees only the workflow files. A command a workflow runs through `make` or a
script isn't in them, so match something the workflow itself has to contain.

`branch-rules` can't see who may bypass a ruleset.
