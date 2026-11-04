---
title: "Declare the network the repository's workflows need"
state: merged
author: keenan
base: main
head: 029e1b9313ad7579c7c7a7b25993d2d9832893de
head_ref: ci/declare-network
created: 2026-11-04T20:47:00Z
merged_base: c1929d2fceb5e9e65204d5eef907d0781b9a5391
merged_head: 029e1b9313ad7579c7c7a7b25993d2d9832893de
merged_by: keenan
merged_at: 2026-11-04T20:48:26Z
---
Both repository workflows need a network: `verify` fetches modules for the build,
vet, license scan, vulnerability scan, packaging, and tests; `release` fetches the
module graph and packaging tools for the tag build.

Until now they relied on the runner's `--container-network bridge` default. A runner
started with `--container-network none` would still take the job and fail at the
first fetch, which is the confusing failure `network:` exists to prevent.

This declares `network: bridge` on both jobs:

- `.vole/workflows/verify.yaml` — the `verify` job
- `.vole/workflows/release.yaml` — the `release` job

The field is already parsed, pinned with the run, and honoured by the runner and the
local run, so this is the follow-up recorded under #138 §5, not a format change.

Checks: `vole workflow check` and `vole workflow run verify` pass.
