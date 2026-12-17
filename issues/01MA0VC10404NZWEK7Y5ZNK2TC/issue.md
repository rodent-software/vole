---
title: "Add first-class matrix support to workflows"
state: open
author: keenan
created: 2026-12-17T01:55:19Z
assignees:
  - keenan
---
Workflows need a way to run the same job across a set of machine targets without copying the whole job definition for each OS/architecture. Paca is the immediate case: its verification needs to run on multiple `platform`/`architecture` guests, each with its own image, and other workflows will want matrices for toolchain versions and similar parameters.

## Design

Treat a matrix as a static expansion at workflow validation/queue time into ordinary jobs. Do not add GitHub-style `${{ }}` expressions and do not make the scheduler or runner matrix-aware.

A job may declare `matrix` as an ordered list of named cases. Each case is a partial job override and must set a unique `name`; the shared job provides the default fields and the `steps`.

Allowed per-case fields:
- `platform`, `architecture`
- `image`, `image-file`
- `runs-on`, `network`, `timeout`
- `env` (merged over the job's `env`)
- `name`, `description` (optional display overrides)

`steps`, `secrets`, and `acts-as` stay shared in v1. Steps read case-specific values from `env`; there is no substitution inside `run`.

Example:

```yaml
version: 1
jobs:
  paca:
    name: Paca guest
    matrix:
      - name: linux-amd64
        platform: linux
        architecture: amd64
        image-file: paca-linux-amd64
      - name: linux-arm64
        platform: linux
        architecture: arm64
        image-file: paca-linux-arm64
      - name: macos-arm64
        platform: macos
        architecture: arm64
        image-file: paca-macos-arm64
    env:
      CGO_ENABLED: "0"
    steps:
      - run: go test ./...
```

Each case expands to a concrete job with key `test@linux-amd64` (using `@`, which cannot occur in a declared job ID, so generated keys cannot collide with hand-written jobs). Add a base-job grouping field on `Job` and the pinned `Run` so CLI/UI selection can address the family and individual variants without parsing keys.

Because expansion happens before queueing, the existing scheduler, guest leasing, image pinning, attestations, required-check gate, combined-result reuse, cancellation, and reruns all see normal jobs. The gate requires every expanded variant; a failure or missing run for any variant blocks landing. Required checks should be understood as one check per variant.

## Limits and validation

- Validate every expanded variant with the existing job checks, including matching `image-file` guests.
- Cap matrix cases per job (16) and expanded jobs per workflow (50), applied during validation.
- Reject duplicate case names and malformed names.
- Reject `pages` on a matrix job unless it expands to exactly one variant.
- Decide release-artifact semantics before allowing `release: true` on a multi-variant job; overlapping release paths from separate runs need an explicit collision policy.
- Reject `coverage` on a matrix job for now unless multiple reports are given clear display semantics.

## CLI and local runs

- `vole workflow run --job test` selects all variants; `--job test@linux-amd64` selects one.
- An unfiltered local run executes variants this machine can host and reports skipped guests; explicitly selecting an unavailable variant still refuses.
- `vole run list`/UI distinguish the base job from its variants and group them visually.

## Acceptance

- Parsing and validation accept the example, expand it deterministically, and reject duplicate names, unknown case fields, bad guests/images, and over-limit expansion.
- A push queues one run per variant with the right pinned platform, architecture, image, labels, and env.
- Required checks require all variants; a missing/failed variant is a gap and combined-result reuse works per variant.
- Local selection runs/filteres variants as above, with tests for `--job` family and variant selection.
- Documentation updates the workflow reference and removes matrix from the unsupported list.
