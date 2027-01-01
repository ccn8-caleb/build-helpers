# 003 Get short-lived cloud credentials for local test runs from Kintsugi's OpenBao

## Status

Decided (2026-12-02).

**Update (2027-01-01):** `baosetup` and the OpenBao setup this record describes are no longer in
Kintsugi's repository. The decision stands, but the setup now uses OpenBao's own `bao` commands, so it
works with any OpenBao server:
[the guide](../guides/reference-environments.md#local-credentials-from-openbao) has them. The AWS
credentials' field names, one of the open points below, were confirmed on the pinned plugin with a
stand-in for AWS. The Azure points are still open.

## Context

The real-cloud tests ([decision 002](002-test-releases-against-short-lived-cloud-environments.md))
run in GitHub Actions through OIDC, with no stored secrets. Run from a laptop, they used whatever
the developer's `aws` and `az` CLIs were signed in as: usually an administrator, with long-lived
credentials.

The development machine already runs Kintsugi's OpenBao (`kintsugi/infra/openbao`), a local
secret store with a setup tool (`baosetup`) and a portal that lists what's stored. The question was
how bh's local runs should get cloud credentials from it.

Three facts shaped the options:

- In OpenBao 2.x, the AWS and Azure secrets engines are **external plugins**, not part of the
  server. They have to be downloaded, verified, registered and mounted, which needs a plugin
  directory in OpenBao's configuration.
- OpenBao's Azure engine can add short-lived secrets to an existing app registration, through
  Microsoft Graph. Graph **application permissions can't be scoped to particular apps**: that's
  how Entra ID's permission model works. The engine's own docs ask for
  `Application.ReadWrite.All`, which covers every app registration in the tenant, whenever its
  own key rotation (`rotate-root`) is used.
- Checking both sides showed that isn't necessary. In this mode, the engine's source makes only
  these Graph calls: get and list applications, `addPassword` and `removePassword`, on the target
  app and on its own app. It makes no service-principal or group calls unless a role uses groups.
  Microsoft's Graph reference accepts **`Application.ReadWrite.OwnedBy`** for every one of them,
  as the least-privileged permission for the password calls. It *"cannot update any apps that it
  is not an owner of"*, and an app's owners may include *"the associated service principal, or
  another service principal"*. Made an owner of the target app and of its own app, the engine can
  manage exactly those two.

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
can only assume the e2e role. A static Azure secret, avoiding a Graph permission altogether.

**C. Both dynamic (chosen).** Both engines. Each run gets an STS session and a new Azure client
secret, which is deleted when the run ends. The Azure engine's identity holds
`Application.ReadWrite.OwnedBy` and owns the e2e app and its own app.

## Decision

Option C, chosen by the maintainer. It was first weighed with `Application.ReadWrite.All`; at the
maintainer's request the narrower route was then checked and taken (see Context).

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
  app with `Application.ReadWrite.OwnedBy` (admin consent as code), added as an owner of the e2e
  app and of itself. `openbao_graph_permission = "Application.ReadWrite.All"` remains as a
  fallback, in case the engine turns out to need more than the docs say.
- **bh gets `testenv/cmd/baoenv`** (standard library only). It fetches one run's credentials,
  signs `az` in under a temporary config directory, runs the command, and revokes the leases.
  `E2E_SECRETS=openbao make e2e-<cloud>` uses it. Without it, runs use the CLIs' own sign-ins, as
  before.

## Consequences

- Better: local runs use the restricted e2e identities with credentials that last one run. The
  Azure secret is deleted afterwards. After rotation, nobody but OpenBao knows the engines' own
  keys.
- Worse: OpenBao on a development machine (plain HTTP on loopback, a static unseal key next to
  its data) holds the engines' keys. The Azure engine's identity can manage the e2e app and its
  own, and **create** new app registrations (which start with no permissions), but can't touch
  any other existing app. Prefer a test tenant anyway. If this becomes unacceptable, switch Azure
  to option B by deleting the Azure role and storing the e2e app's secret in KV. The rest stays.
- A narrower option exists if creating apps is too much: an Entra ID custom role with only the
  credential-update permission, assigned at the scope of the one app. That needs an Entra ID P1
  licence, and it wasn't checked against the engine.
- OpenBao's configuration now includes a plugin directory, and its container runs third-party
  plugin binaries. Only checksum-verified, catalog-registered binaries run, from a read-only mount.
- Upgrading a plugin means changing its pinned version and digests in `baosetup`.
- The engines' documentation on openbao.org currently returns 404. Behaviour was taken from the
  plugin source and its own docs, so the first real run should confirm it: the AWS credentials'
  field names, Azure secret propagation, and that `OwnedBy` with ownership works as Microsoft's
  docs say (if not, use the `All` fallback and record why).

## Input

The maintainer chose dynamic credentials for both clouds, the restricted e2e identities, and
extending Kintsugi's `baosetup`, on 2026-12-02. The first draft of this record said the Azure
engine needed tenant-wide `Application.ReadWrite.All`. The maintainer recalled that this is a
property of Entra's permission model rather than a fixed requirement and asked to narrow it, which
led to the `OwnedBy` route above. Corrected before the record was published.
