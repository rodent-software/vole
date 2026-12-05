---
title: "Run local workflows through Paca"
state: merged
author: keenan
base: main
head: 6828367af22ad72bb5f1770e8c6b9e292085a978
head_ref: feat/local-paca-run
created: 2026-12-05T06:38:48Z
merged_base: 2b2d44de3030b67dc0a4edb1672c4d6d5fd4ec8c
merged_head: 5f27d00dc4f49e31fe0b57ae10f2b240e1624d79
merged_by: keenan
merged_at: 2026-12-05T16:12:49Z
---
Makes `vole workflow run` use the same backend seam as a runner.

- New `--executor paca` selects `ci/execute/paca`; container remains the
  default.
- `runWorkflowJobs` and `runJobLocally` take `execute.Executor` plus explicit
  network/memory/CPU defaults instead of `*container.Backend`.
- Paca local runs offer `network: none`; a job asking for bridge/services is
  refused, not silently degraded. The workflow image must already be a prepared
  local Paca image.
- Help, `docs/workflows.md` and `docs/cli.md` describe the new path.

Verified locally on the Xcode workflow: `xcodebuild` succeeded and ran Hello
without Docker/Podman; artifacts remain a runner-only feature. `go test ./...`
passes.
