# GitHub helpers

`ci github` (alias `gh`) covers the parts of GitHub Actions that are easy to get subtly wrong in
shell: writing step outputs and env vars, adding to the job summary, and keeping one up-to-date
comment on a pull request. Source: `tasks/github/`.

## Step outputs and env vars

[`ci github output`](/reference/ci/github/output/) and [`ci github env`](/reference/ci/github/env/)
take `KEY=VALUE` pairs and append them to the files GitHub Actions reads between steps:

| Command | File (from env var) | Later steps read it as |
| --- | --- | --- |
| `output` | `$GITHUB_OUTPUT` | `${{ steps.<id>.outputs.KEY }}` |
| `env` | `$GITHUB_ENV` | `$KEY` in every later step of the job |

```sh
ci gh output version=v1.4.0 sha=$GITHUB_SHA
git log -5 --oneline | ci gh output changes=-      # KEY=- reads the value from stdin
```

**How it works**

- Single-line values are written as `KEY=VALUE`.
- Multi-line values use GitHub's heredoc form, `KEY<<DELIMITER ... DELIMITER`. The delimiter is
  random (`ghadelimiter_` plus 16 hex characters) and is regenerated if the value happens to
  contain it, so a value can never end the block early. Hand-rolled `echo "x<<EOF"` snippets break
  when the value itself contains `EOF`.
- With `KEY=-`, stdin is read in full and trailing newlines are trimmed.
- All pairs are validated before anything is written. A malformed pair such as `version` with no
  `=` is a usage error (exit 2).
- If the env var isn't set (you're not inside Actions), the entries are printed to stdout instead,
  with a note on stderr.

## Job summary

[`ci github summary`](/reference/ci/github/summary/) appends Markdown to `$GITHUB_STEP_SUMMARY`,
which GitHub renders on the workflow run's summary page. It reads the files you pass, or stdin
when there are none, and makes sure the content ends with a newline so the next addition starts
on its own line.

```sh
ci tf plan-summary -p tfplan -o markdown | ci gh summary
ci gh summary report.md coverage.md
```

## Pull request comments

[`ci github comment`](/reference/ci/github/comment/) posts a comment on a pull request through the
GitHub REST API. Its main feature is **sticky comments** with `--marker`:

```sh
ci gh comment --marker tf-plan -F plan.md
```

**How `--marker` works**

1. The body gets a hidden first line: `<!-- ci-comment:tf-plan -->`. HTML comments don't show up
   in the rendered comment.
2. Before posting, it lists the PR's comments, 100 per page, and looks for one containing that
   exact marker line.
3. If it finds one, it **edits** that comment (`PATCH`). Otherwise it **creates** one (`POST`).

So a workflow that runs on every push keeps one current comment instead of piling up a new one per
run. Use different markers for different kinds of comment (`tf-plan`, `coverage`, ...). Without
`--marker`, every run posts a new comment.

**Inputs and defaults**

| Setting | Flag | Default |
| --- | --- | --- |
| PR number | `--pr` | Parsed from `GITHUB_REF` (`refs/pull/<n>/merge`), set on `pull_request` events |
| Repository | `--repo` | `GITHUB_REPOSITORY` |
| Body | `-F, --body-file` | `-`, meaning stdin. An empty body is a usage error |
| API base URL | `--api` | `GITHUB_API_URL`, else `https://api.github.com`. This is also how GitHub Enterprise Server works |
| Token | (env only) | `GITHUB_TOKEN`, else `GH_TOKEN` |

The comment's URL is printed to stdout. API errors include the HTTP status and the start of
GitHub's response body.

> **Permissions:** the workflow's token needs `pull-requests: write` to comment on PRs. Add
> `permissions: { pull-requests: write }` to the job or workflow.

> **Caveat:** any comment containing the marker line counts as a match, including one where someone
> quoted the raw marker. In practice that's very unlikely, because the marker is invisible in
> rendered comments.
