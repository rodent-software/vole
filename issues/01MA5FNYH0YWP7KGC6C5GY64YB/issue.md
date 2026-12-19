---
title: "ci: explore using Paca secret mounts in workflows"
state: closed
author: keenan
created: 2026-12-18T21:07:13Z
labels:
  - ci
---
Paca has added a host secret store and read-only secret mounts for runs, named
VMs and Pacafile builds. Explore whether and how Vole workflows should use
them instead of Vole's current `secrets.env` share/copy path.

Paca side:

- issue: https://rodent.software/paca/issues/01MA52KEMRK1DN5AR6Y08PRFPQ
- change request: https://rodent.software/paca/changes/01MA5F6RTBEN8MQFP97PSMK6D7

The Paca change provides:

- `paca secret set|ls|rm` backed by a host store (macOS Keychain, Linux
  Secret Service, Windows Credential Manager or a `0700`/`0600` file fallback).
- Host providers for `store:`, `env:`, `file:` and `command:` sources.
- `--secret <id>=<source>[,target=<guest-path>]` on `paca run` and
  `paca create`. Values are resolved on the host, staged outside the run
  directory, mounted read-only at the target, and linked into the guest.
- Pacafile build secret mounts using the same host-side path.
- Secret mount contents excluded from image commits, rootfs exports, build
  cache snapshots and logs, with cleanup on stop and `paca gc`.

## Current Vole behavior

- Repository secrets live in Vole's encrypted secret store and are delivered to
  the runner through the job lease.
- The runner renders delivered values into `secrets.env` in the run directory,
  shares that directory at `/run/vole`, and each step sources the file to get
  environment variables. Local `vole workflow run` does the same with a
  temporary directory.
- The Paca executor uses ordinary `paca create --share` on Linux/macOS, or
  `paca cp` copy-in when the warm pool/copy-in path is active. It does not use
  `paca secret` or Paca `--secret`.
- `.vole/images` rejects `build.secrets` and step `secrets` today, and the
  executor builds image definitions itself with `paca create`/`exec`/`commit`
  rather than `paca build`.
- Vole owns runner masking/redaction of delivered values.

## Questions to resolve

- Should Vole keep the workflow contract that each declared secret is an
  environment variable in steps, or introduce file-based secret access? A
  minimal adoption could mount `secrets.env` itself with
  `--secret id=secrets=file:<host-secrets.env>,target=/run/vole/secrets.env`
  while preserving existing workflow syntax.
- Paca currently rejects `--secret` with `--pool` and snapshots. Vole's macOS
  executor uses the warm pool and copy-in path. Should Paca support attaching
  secret mounts to a pool lease after claim (without baking them into the idle
  slot/snapshot), or should Vole disable pool/copy-in for secret-bearing jobs?
- Should local `vole workflow run` use the same mount path as runners?
- Should Vole allow build/step secrets in `.vole/images` now that Paca can mount
  them, and wire `--secret` through the executor's image-build path?
- Where should values come from: keep Vole's repository secret store/lease as
  the source of truth and pass host temp files or `file:`/`env:` sources to
  Paca, or integrate with `paca secret`? Avoid duplicating secret storage or
  weakening repository ACLs and lease records.
- How do cleanup, rotation, read-only semantics and error reporting fit the
  runner lifecycle, especially when a job is cancelled or a runner restarts?
- Document clearly that mounted secrets remain readable to processes in the
  job's VM; Vole still owns workflow trust and log masking.

## Acceptance

- A written recommendation on whether Vole should adopt Paca secret mounts for
  runner jobs, local workflow runs and image builds, including backward
  compatibility and warm-pool/snapshot implications.
- If adopted, a design and implementation plan that preserves existing
  workflow `secrets` syntax by default or explicitly documents any change.
- Fake-Paca CLI tests covering the new flags and failure paths, plus a live
  smoke test on Linux and macOS runners verifying a step can read a declared
  secret and that Vole masking still applies.
- No change to repository secret ACLs, lease version records or the trust model
  without an explicit decision.

## Not in scope

- Replacing Vole's repository secret store, lease delivery, ACL checks or log
  redaction.
- A hosted secret manager.
- Letting job VM processes see secrets without explicit workflow declaration.
