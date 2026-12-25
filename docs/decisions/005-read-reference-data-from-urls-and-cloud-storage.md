# 005 Read reference data from URLs, repositories and cloud storage through one shared reader

## Status

Draft (2026-12-25). Nothing is built. The open questions are at the end.

## Context

`bh align` reads its policy from a local directory. A pipeline that isn't in the policy's
repository has to check that repository out, or download the files, before it can run bh. Other
commands take files that are just as often kept somewhere else: the schemas and CRDs of
`bh k8s validate`, for example.

The owner asked for policies that can come from URLs, S3 and Azure file storage, and ideally for
one tool inside bh that pulls any reference data like this from a URL or cloud storage.

Constraints:

- **Commands reach clouds through the clouds' own CLIs** (`aws`, `az`, `gcloud`), with whatever
  sign-in they have. bh has no cloud SDKs, and holds no credentials.
- **Reference data decides whether a check passes.** Someone who can change it, or make bh read an
  old copy, can turn a check off.
- **A policy isn't only its two files.** Its rules link to headings in documents beside its
  directory, and `bh align` fails if one is missing.

## Criteria

- One implementation for every command, and one way to write a location.
- No new credentials, and no secret in an argument, a log or an error.
- A failure to read is a failure of the command, never a quiet fallback.
- It can be pinned, so a run can be repeated.
- Few or no new dependencies.

## Options

### How it's built

**A. Leave it to the pipeline.** `aws s3 cp` or a second checkout before bh. Nothing to build, but
every pipeline repeats it, and that is the kind of shell snippet bh exists to replace.

**B. Cloud SDKs or a library** (such as `go-getter` or `gocloud.dev`). Many sources at once, for a
large tree of dependencies to keep current, and sign-in that can behave differently from the CLIs
the other commands use. **[guess: from general knowledge, not measured]**

**C. A small reader of bh's own, over HTTPS and the clouds' CLIs (recommended).** It fits how bh
works today. The cloud's CLI has to be installed, as it already is wherever bh deploys.

### How it runs

**When a command needs it (recommended).** A command reads the location, uses the data and exits.

**A background process** that keeps copies fresh. Quicker for repeated runs, but it's a service to
install, watch and secure, CI jobs are too short to gain from it, and a check could use an old copy
without saying so.

## Decision

Option C, run when it's needed: a package, `internal/source`, that any command can use, and a
command, `bh fetch`, for everything else.

### Locations

| Location | Read with | Pin with |
| --- | --- | --- |
| `path/to/dir` | The file system | |
| `https://host/path` | HTTPS | `--sha256` |
| `github://owner/repo/path?ref=v1` | GitHub's API, with `GITHUB_TOKEN` | `ref`: a tag or commit |
| `s3://bucket/path` | `aws` | `?versionId=` |
| `gs://bucket/path` | `gcloud` | `#generation` |
| `https://<account>.blob.core.windows.net/container/path` | `az storage blob`, signed in | `?versionid=` |
| `https://<account>.file.core.windows.net/share/path` | `az storage file`, signed in | `?sharesnapshot=` |

Azure's are its own URLs, so they can be pasted from the portal. An Azure URL that carries a SAS
token is refused, since the token would end up in logs.

### Commands

```sh
bh align check --policy github://acme/policies/alignment?ref=v3
bh align check --policy s3://acme-policies/alignment
bh fetch https://example.com/crds.yaml crds.yaml --sha256 <digest>
bh fetch https://acme.file.core.windows.net/reference/zones.json -
```

A command asks for files by name, relative to its location: `projects.json`, `rules.json`, then the
documents the rules link to. So bh never has to list a directory, which HTTPS can't do, and which
needs a wider permission on the others. Pins on a single object (`versionId`, `--sha256`) only work
with `bh fetch`, which reads one file. A policy is several, so it's pinned with `ref`, a share
snapshot or a versioned path.

### Safety

- **HTTPS only.** Plain HTTP is refused, and so is a redirect to it. No token is sent to a plain
  `https://` location.
- **Nothing cached.** Every run reads the source, and fails if it can't. bh never uses an old copy.
- **Limits:** a timeout, and 10 MB per file for a command's own reads. `bh fetch` has a flag to
  raise it.
- **Relative names stay under the location's root:** a policy can't make bh read `../../secrets`.
- **Data only.** What's fetched is parsed as strictly as a local file, and never run.
- **Where it came from is logged,** with the commit or version when the source has one.

## Consequences

- **Better:** a policy can live in one place and be used from any pipeline without a checkout. Later
  commands get remote input by using the package.
- **Worse:** a check now depends on something it reads over the network, and whoever can write to
  that location controls the check. Pinning is the defence, and the docs have to say so.
- **Next,** once decided:
  1. `internal/source` with local paths, HTTPS and GitHub, and `bh align --policy` using it.
  2. S3 and both kinds of Azure storage, then `bh fetch`.
  3. Google Cloud Storage, when something needs it.
  4. `bh k8s validate --crd` and other file flags, one at a time.
- **Undo:** the commands go back to local paths, and `bh fetch` before them does the rest.

## Open questions

1. **Does "background" mean shared by bh's commands, or a process that keeps running?** Proposed:
   shared, for the reasons above.
2. **Should an unpinned remote policy be allowed?** Proposed: yes, with the source logged. Requiring
   a pin is safer, but every policy change would then need a change in each pipeline.
3. **Is GitHub first the right order?** Proposed: yes. A policy usually lives in a repository, where
   changes are reviewed. S3 and Azure follow in the next release.

## Input

- Owner, 2026-12-25: wants policies sourced from URLs, S3 buckets and Azure file storage, and
  ideally a background tool in bh that can pull any reference data from a URL or cloud storage.
