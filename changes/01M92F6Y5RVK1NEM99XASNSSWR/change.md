---
title: "Queue only the workflow a manual dispatch names"
state: merged
author: keenan
base: main
head: 2b2d44de3030b67dc0a4edb1672c4d6d5fd4ec8c
head_ref: fix/dispatch-workflow
created: 2026-12-05T06:45:36Z
merged_base: 43db2dfd9196c1458b9f989c5b2534cee6471fd6
merged_head: 2b2d44de3030b67dc0a4edb1672c4d6d5fd4ec8c
merged_by: keenan
merged_at: 2026-12-05T16:00:24Z
---
Fixes manual dispatch fan-out.

`dispatchWorkflow` validated the named workflow but then queued by trigger alone,
so every workflow declaring `workflow-dispatch` ran. With the Paca workflows, a
single Xcode dispatch queued Xcode, smoke and secret jobs.

- Add `workflow` to `queueSpec`; `queue` skips workflows whose path does not match.
- Set it in `dispatchWorkflow` from the already-resolved path.
- Add a regression test with two dispatchable workflows: dispatching `a.yaml`
  queues one run and never `b.yaml`.

Observed live before the fix: `workflow dispatch --workflow
.vole/workflows/macos-secret.yaml` returned `queued 3 run(s)`. `go test ./...`
passes, including the full server package.
