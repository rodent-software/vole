---
title: "Mount job secrets read-only through Paca"
state: merged
author: keenan
base: main
head: 7b2e243753bbfc327342dd296e95e01d149c835e
head_ref: ci-paca-secret-mounts
closes:
  - 01MA5FNYH0YWP7KGC6C5GY64YB
created: 2026-12-18T23:39:09Z
merged_base: 98ff429f571ac30e25ba7118f91e289b20648d56
merged_head: 7b2e243753bbfc327342dd296e95e01d149c835e
merged_by: keenan
merged_at: 2026-12-19T17:16:05Z
---
Implements the recommendation in #496: Vole now hands job secrets to Paca as
read-only secret mounts instead of writing `secrets.env` into the `/run/vole`
share.

## What changed

- `execute.Spec` gains `SecretsSource`, the host path of the rendered secrets
  file paired with the existing guest-side `SecretsFile`. The Paca backend
  refuses a half-specified pair and emits
  `--secret vole-secrets=file:<host-path>,target=/run/vole/secrets.env` only
  when delivered values exist. The `SecretsFile`/`StepScript`/`SecretsEnv`
  contract for steps is unchanged.
- The runner and local `vole workflow run` render each attempt's secrets to a
  mode-`0600` file in a private mode-`0700` temporary directory outside
  `/run/vole`, then remove that host copy as soon as `Start` returns (and on
  every earlier failure path). Paca stages its own read-only copy and handles
  cleanup on stop/remove/gc.
- Jobs that receive secrets cold-boot on macOS instead of claiming a warm-pool
  slot or using the copy-in share path, so the read-only mount never enters a
  pool slot or snapshot. Jobs without secrets keep the existing pool behavior.
- Repository secret ACLs, lease version records, log masking, missing-secret
  behavior, and the workflow `secrets:` syntax are unchanged. `.vole/images`
  build/step secrets remain refused.
- Updated `docs/workflows.md` and `docs/runner.md` for the read-only mount,
  host-side cleanup, macOS warm-pool bypass, VM-wide readability, and the
  image-build boundary.

## Verification

- `go test ./ci/execute/... ./cmd/vole ./ci/agent` passed.
- Targeted `go test -race` for `ci/execute/paca`, `cmd/vole`, `ci/agent`, and
  the secret runner/local tests in `server` passed.
- New fake-Paca tests assert the `--secret` flag and target, no `--pool` or
  copy-in shares for secret jobs, no flag when all values are missing, create
  failure cleanup without leaking values, local-run parity, host temp-file
  removal after create and on failure, and that values never reach arguments.
- `go run ./cmd/vole workflow check` reported `ok: 3 workflow(s)`.
- `go test ./server -parallel 4` passed apart from the existing
  `TestFrontDoorSocketIsPrivateAndReplaceable` socket flake, which passed alone.
- Live Linux/macOS runner smoke tests were not run here because `paca` is not
  installed on this host.
