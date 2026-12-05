---
title: "Paca executor: copy the job tree in and out"
state: closed
author: keenan
base: feat/paca-image-file
head: 7df881007388dab60be606e8656fc15eda01e767
head_ref: feat/paca-copy-in
created: 2026-12-05T17:03:57Z
---
Phase 6 of the Tart-parity plan: the job tree is copy-in by default, not a live
virtiofs mount.

- `Start` no longer adds `spec.Work` to the share list. It runs `paca cp
  <checkout> <attempt>:/workspace` after create, and mounts only the cache and
  `/run/vole`.
- `execute.Sandbox` gains `CopyOut`, called by the runner before artifacts and a
  site are read. The container backend implements it as a no-op because its bind
  mount already shares the tree; Paca copies `/workspace` back with `paca cp`.
- A failed local Paca run also copies the partial tree back, so the developer's
  next attempt sees what the step wrote.
- Docs and the executor test cover the copy-in and copy-out commands.

Known edge: `paca cp` extracts over the host tree, so a file the guest deletes
during the job is not deleted on the host. That is a follow-up in Paca #25; the
checkout is still fresh and the published artifacts are the guest's versions.

Verification: `go test ./ci/execute/... ./ci/container ./ci/agent ./cmd/vole`
passes; the Paca test asserts both `cp` directions and the absence of a
workspace share.

This is stacked on #440 (phase 3) and should land after it.

Refs 01M92FQ9DWT0P1SDR6DS6RCKNB.
