# 003 Get short-lived cloud credentials for local test runs from Kintsugi's OpenBao

## Status

Decided (2026-12-02).

## Context

The real-cloud tests ([decision 002](002-test-releases-against-short-lived-cloud-environments.md))
run in GitHub Actions through OIDC, with no stored secrets. Run from a laptop, they used whatever
the developer's `aws` and `az` CLIs were signed in as: usually an administrator, with long-lived
credentials.

The development machine already runs Kintsugi's OpenBao (`kintsugi/infra/openbao`), a local
secret store with a setup tool (`baosetup`) and a portal that lists what's stored. The question was
how bh's local runs should get cloud credentials from it.

Two facts shaped the options:

- In OpenBao 2.x, the AWS and Azure secrets engines are **external plugins**, not part of the
  server. They have to be downloaded, verified, registered and mounted, which needs a plugin
  directory in OpenBao's configuration.
- OpenBao's Azure engine can add short-lived secrets to an existing app registration. For that,
  its own identity needs Microsoft Graph's **`Application.ReadWrite.All`**, an application
  permission that applies to every app registration in the tenant. The narrower
  `Application.ReadWrite.OwnedBy` only works when the engine creates new service principals, which
  would then also need the right to assign Azure roles.

## Criteria

- No long-lived, broadly privileged cloud key used for test runs.
- Local runs use the same restricted identities as CI.
- Fits Kintsugi's existing setup tool and conventions, and works for other projects too.
- Little to set up and run for one maintainer.
- No new dependency in bh.

## Options

**A. Static keys in KV.** The e2e identities' access key and client secret stored at
`secret/kintsugi/build-helpers/<NAME>`, listed and age-flagged by Kintsugi. No plugins, but two
long-lived keys to rotate by hand.

**B. AWS dynamic, Azure static.** Short-lived STS credentials from the AWS engine, whose identity
can only assume the e2e role. A static Azure secret, because of the Graph permission.

**C. Both dynamic (chosen).** Both engines. Each run gets an STS session and a new Azure client
secret, which is deleted when the run ends. The Azure engine's identity holds
`Application.ReadWrite.All` on the tenant.

## Decision

Option C, chosen by the maintainer after weighing the Graph permission against B.

- **Kintsugi's `baosetup` gains generic steps,** usable by any project:
  - `-cloud-engines` installs pinned plugin releases (AWS `v0.3.3`, Azure `v0.23.1`), refusing
    any archive whose SHA-256 differs from the digest recorded in the tool, then registers and
    mounts them.
  - `-aws-root` and `-azure-root` take each engine's first credential on stdin, piped from the
    cloud CLI, and have OpenBao rotate it at once.
  - `-consumer <project>` writes the project's engine roles, a policy limited to its own
    credentials and `secret/kintsugi/<project>/…`, and a token.
- **The engines' identities come from bh's bootstrap templates** (`openbao_engine`, on by
  default). AWS: an IAM user that can only assume the e2e role and rotate its own key. Azure: an
  app with the Graph permission, granted with admin consent.
- **bh gets `testenv/cmd/baoenv`** (standard library only). It fetches one run's credentials,
  signs `az` in under a temporary config directory, runs the command, and revokes the leases.
  `E2E_SECRETS=openbao make e2e-<cloud>` uses it. Without it, runs use the CLIs' own sign-ins, as
  before.

## Consequences

- Better: local runs use the restricted e2e identities with credentials that last one run. The
  Azure secret is deleted afterwards. After rotation, nobody but OpenBao knows the engines' own
  keys.
- Worse: the Azure engine's identity can change any app registration in the tenant, and OpenBao
  on a development machine (plain HTTP on loopback, a static unseal key next to its data) holds
  its secret. **Use a test tenant.** If that becomes unacceptable, switch Azure to option B by
  deleting the Azure role and storing the e2e app's secret in KV. The rest stays.
- OpenBao's configuration now includes a plugin directory, and its container runs third-party
  plugin binaries. Only checksum-verified, catalog-registered binaries run, from a read-only mount.
- Upgrading a plugin means changing its pinned version and digests in `baosetup`.
- The engines' documentation on openbao.org currently returns 404. Behaviour was taken from the
  plugin source and its own docs, so the first real run should confirm it, in particular the AWS
  credentials' field names and Azure secret propagation.

## Input

The maintainer chose dynamic credentials for both clouds, the restricted e2e identities, and
extending Kintsugi's `baosetup`, on 2026-12-02. That choice was made knowing about the tenant-wide
Graph permission.
