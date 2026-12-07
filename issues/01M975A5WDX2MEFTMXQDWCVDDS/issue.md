---
title: "Paca executor: pull remote image: references from Git + LFS"
state: closed
author: keenan
created: 2026-12-07T02:28:49Z
labels:
  - ci
assignees:
  - keenan
---
The Paca executor currently requires an already-prepared local image. Paca now
supports remote Git + LFS references and `paca image pull`, so jobs should be
able to name a `paca://` image directly.

Paca side:

- store: https://rodent.software/paca/issues/01M97071WPGYMRD8TBBBYDE2WW
- CLI push/pull change request:
  https://rodent.software/paca/changes/01M974CRM06ET2JWYJNBNH42HZ
- final distribution change request:
  https://rodent.software/paca/changes/01M974STJG4FBP5BPP21WYMBFR

## Goal

Resolve a remote `paca://host/repo/images/name[:tag][@sha256:...]` reference in
`ci/execute/paca.Prepare` without falling back to OCI or Tart.

## Work

- Accept `paca://` references in workflow image validation. The current
  `ci.ValidImageRef` rejects `://` because it only knows OCI references.
- Keep bare local image names and `image-file:` behavior unchanged.
- In `Prepare`, if the reference is not already installed, run
  `paca image pull <reference>` through `PACA_BIN`/`PACA_HOME` and then resolve
  the resulting local image.
- Prefer a digest-pinned reference when one is supplied. Tags remain aliases.
- Fail the job with a clear log message when the remote is unconfigured, auth or
  host-key verification fails, the repository is missing, or the image has no
  `agent.json`.
- Do not add a second credential or token: the runner's SSH identity and Paca
  remote configuration are the auth path.
- Document the runner environment:
  `PACA_GITLFS_REMOTE`/`PACA_GITLFS_PREFIX` or `PACA_GITLFS_CONFIG`, plus
  `PACA_BIN` and `PACA_HOME`.
- Add fake-CLI tests for the pull command and failure paths, and a live smoke
  test with a prepared macOS image in a private Vole repository.

## Acceptance

- A workflow job can name a prepared macOS image via `paca://...` and run on a
  Paca runner with no local pre-pull.
- A digest-pinned remote reference resolves to the expected local image.
- Local image names still work and do not trigger a pull.
- Missing config, auth failure, missing repo and missing agent all fail closed
  with useful output.
- No OCI/Tart path is introduced.

## Not in scope

- Building images on the runner.
- Automatic image-file expansion.
- Windows/HCS execution.
- Changing Paca's image manifest or store protocol.
