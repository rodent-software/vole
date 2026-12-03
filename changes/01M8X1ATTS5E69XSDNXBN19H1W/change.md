---
title: "Rewrite documentation around reader tasks"
state: merged
author: keenan
base: main
head: d1f44d838966c0a4762073f12375ec7562582fdf
head_ref: docs/reader-guides
closes:
  - 01M8X053HBCGC9KQ37R7RNREAS
created: 2026-12-03T04:06:51Z
merged_base: 9103f6a83e4706df00320eeffba654df537f97a8
merged_head: d1f44d838966c0a4762073f12375ec7562582fdf
merged_by: keenan
merged_at: 2026-12-03T04:18:20Z
---
Rework the documentation around reader goals and a clear first-success path. Rewrite the overview, README, installation, quickstart, issues, change requests, LFS, releases, sites, and backup guides; improve the account, configuration, customization, runner, workflow, and platform deployment guides. Consolidate the old reference pages into their task guides, update navigation and CLI help links, and add the Mermaid diagrams and license used by the guides.

Correctness fixes include LFS archive contents, audited admin overrides for frozen releases, complete workflow and review examples, runner setup order, trusted-proxy defaults, the macOS launchd group, and consistent cloud-init SSH modes.

Verification:
- vole workflow check
- vole workflow run verify
- python3 scripts/check-links.py
- python3 scripts/check-deploy.py
- mkdocs build --strict
- Throwaway-instance quickstart and offline issue reads
- Two-account protected-branch review, stale approval, merge, and linked-issue close
- Backup and restore with integrity checks and index rebuild
- Release attachment/download/channel behavior and site publication

Not exercised on real macOS or Windows machines. The Git LFS client was unavailable locally; LFS archive behavior is covered by the source tests in the verify workflow.
