---
title: "Bound the runner's image storage by age"
state: merged
author: keenan
base: main
head: 3455902aa415e013b0e5525e3fd2271a2b1a4e9a
head_ref: runner-image-prune
closes:
  - 01M8CR0RN88JF14PKAZ0D387ND
created: 2026-11-30T22:13:28Z
merged_base: 1a9b383890c40885709804293cd3a75e775f06a0
merged_head: 3455902aa415e013b0e5525e3fd2271a2b1a4e9a
merged_by: keenan
merged_at: 2026-11-30T22:23:21Z
---
## What

Adds `--image-max-age` (default `168h`, `0` keeps every image) and a runner-side
trimmer that reclaims image storage through the runtime's own prune at startup
and on `cacheTrimInterval`.

## Decisions from the issue's open questions

- **Shape: age, not size or free-space.** The runtime owns image storage and
  its layers are shared, so Vole cannot measure what removing one tag frees or
  express a byte cap in `image prune`. Age is the unit docker, podman, and
  nerdctl all express natively (`--filter until=...`). Free space below the
  reserve is a symptom, not a bound: the bytes the runner needs back are the
  ones the reserve cannot touch.
- **Default: on, 168h.** A runner nobody configured should not grow without
  bound. An operator who manages images elsewhere sets `0`.
- **Built tags: age-based expiry, constrained by pull policy.** Expiring a
  `vole/image-file:*` tag costs a rebuild that needs the runtime's network.
  With `--container-pull never` the runner therefore keeps every tagged image
  and prunes dangling layers only, and says so once at startup. With `missing`
  or `always`, a rebuild is allowed by the operator's own policy.
- **Location: primitive in `ci/container`, policy in `ci/agent`.** `PruneImages`
  is reusable by `vole workflow run` later; the beat and the guard sit beside
  the existing cache and checkout trimmers.

## Safety

- A job holds a read guard from before `resolveImage` until its container is
  up; a prune takes the same guard exclusively and gives way (`TryLock`) rather
  than racing a lease or blocking on a build.
- A running container's image is protected by the runtime's own prune.
- A runtime that cannot prune is reported once and then left alone. The runner
  keeps serving.
- The reclaimed amount is the runtime's reported total, printed in the same
  form as the job-cache trimmer.

## Verification

- `go test ./...`
- `go test -race ./ci/agent ./ci/container`
- `vole workflow check`
- `vole help --markdown` regenerated `docs/cli.md`; `docs/runner.md` and
  `docs/deploy/runner.md` updated.
