---
title: "Pull paca:// remote images in the Paca executor"
state: merged
author: keenan
base: main
head: 9aa319e7728dfb2c6131fe946b30d55418006059
head_ref: paca-remote-images
closes:
  - 01M975A5WDX2MEFTMXQDWCVDDS
created: 2026-12-07T02:36:40Z
merged_base: 93c53635723b176e48c8adc2b6e6051aa6243111
merged_head: 9aa319e7728dfb2c6131fe946b30d55418006059
merged_by: keenan
merged_at: 2026-12-07T02:43:21Z
---
## Why

#445 asks the Paca executor to resolve a prepared image directly from a Paca
Git + LFS remote. Workflow validation rejected every `://` scheme, so a
`paca://` reference could not reach the executor. The pull is the only auth
path: Paca uses the runner's SSH identity and remote configuration, and Vole
adds no second credential.

## What changed

- `ci.ValidImageRef` accepts `paca://...`, and `ci.ParsePacaImageRef` validates
  the host/repository path, optional tag, and optional `sha256` digest. Other
  URL schemes are still refused. The same validation covers job images, service
  images, and an image-file `from`.
- `paca.Executor.Prepare` resolves a `paca://` reference by pulling it with
  `paca image pull <reference> --name <local>` through `PACA_BIN`/`PACA_HOME`.
  A digest-pinned reference is named by its digest, so tags for one digest share
  a local image; a tag-only reference is named by its canonical form. A prepared
  local image is reused without a pull.
- After a pull the executor requires `agent.json` and fails closed, before
  `Start`, with Paca's stderr in the log when the remote is unconfigured, auth
  or host-key verification fails, the repository is missing, or the image has no
  agent.
- A container executor refuses a `paca://` reference with a pointer to
  `--executor paca` instead of handing it to Docker.
- Bare local names and image-file behavior are unchanged; a local name never
  triggers a pull.
- `docs/runner.md` documents `PACA_BIN`, `PACA_HOME`, `PACA_GITLFS_REMOTE` /
  `PACA_GITLFS_PREFIX`, `PACA_GITLFS_CONFIG`, and the auth path.
  `docs/workflows.md` documents `paca://` in `image` and image-file `from`.

## Tests

- `ci`: `paca://` accepted; malformed name, tag, digest, and other schemes
  rejected; canonical parsing.
- `ci/execute/paca`: fake-CLI pull, reuse, digest preference across tags, local
  image without a pull, pull failure with stderr, missing agent, malformed
  reference.
- `ci/container`: `paca://` refused with a clear message.

## Verification

`vole workflow run verify` passed in full: formatting, vet, build, macOS and
Windows builds, licenses, govulncheck, installer and deployment checks, Markdown
links, generated CLI reference, documentation build, and the race suite.
`vole workflow check` passed.

The live smoke test from #445 was not run: this environment has no Paca binary
or macOS/Paca host. A maintainer with a Paca runner and the private repository
should confirm that a job naming a prepared macOS image by `paca://` runs with no
local pre-pull, and that a digest-pinned reference resolves to the expected
local image.
