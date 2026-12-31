### Added

- **`bh align check` finds repositories that have drifted from a shared policy.** Describe your
  repositories and what you expect of them in two JSON files (default branch, rulesets, files,
  workflow permissions and pinned versions), and it reports what doesn't match, as text, markdown
  or JSON. It only reads. Exceptions carry a reason, and what it can't check is never reported as
  aligned.
