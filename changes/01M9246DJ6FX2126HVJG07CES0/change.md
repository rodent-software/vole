---
title: "Add a Paca executor backend for macOS jobs"
state: merged
author: keenan
base: main
head: 9b3d7b4a2222b0607b0cdbc5f0067669a3361131
head_ref: feat/paca-executor
created: 2026-12-05T03:33:05Z
merged_base: 3d0e3b9a32248026aad14e11bf5dc4e59a338063
merged_head: 9b3d7b4a2222b0607b0cdbc5f0067669a3361131
merged_by: keenan
merged_at: 2026-12-05T03:46:23Z
---
Implements the Paca backend against the landed `ci/execute.Executor` seam.

- `ci/execute/paca`: `Probe` checks `paca version`; `Prepare` resolves a locally
  prepared Paca image (agent marker present); `Start` creates a VM with
  `/workspace`, `/cache` and `/run/vole` shares; `Exec` maps a step to
  `paca exec --user admin --cwd /workspace`; `Stop`/`StopJob` stop/remove the
  run; `Reconcile` removes stale `vole-*` runs; `Prune` is a no-op.
- `Capabilities` reports no network, no services, no per-job limits, and
  non-root steps. A job asking for those is refused before it starts.
- `vole runner --executor paca` selects it; container stays the default. The
  Paca path does not require a container runtime at startup.
- Unit tests use a fake Paca CLI for probe, prepare, start, exec and reconcile;
  docs/cli.md is regenerated.

Current limits, recorded for the next CR:
- The workflow image must already be a prepared local Paca image. `image-file`
  and registry pulls are not wired yet.
- The local `vole workflow run` command still uses the container backend; this
  CR only adds the runner path.
- Services/network/limits are refused rather than approximated.

Depends on Paca #34 (explicit share mount paths and `/workspace`/`/cache`/`/run`
entries in prepared images). After both land, register this Mac with
`--executor paca --label macos`, then bootstrap a `sw_vers` /
`xcodebuild -version` workflow.
