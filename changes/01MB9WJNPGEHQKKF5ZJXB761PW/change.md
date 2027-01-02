---
title: "Publish visual diff report and review history for UI review"
state: open
author: keenan
base: main
head: 055b8f399581442c96dcb06c06b190c488fda8ab
head_ref: feat/ui-review-loop-evidence
created: 2027-01-02T00:25:17Z
---
Two pieces of UI-review loop evidence:

- The Web UI screenshot artifact now includes `visual-report.md`, generated from the same shot list, stabilization, and pixel tolerance as the visual baseline test. It records per-screenshot baseline match/diff counts and writes diff images for mismatches; the report step always succeeds so it reaches the UI reviewer even when the separate visual check fails.
- `vole change threads <id> --format json` now includes submitted reviews (id, author, created, state, head, summary), which lets the UI reviewer see prior review feedback and lets lemming bound repeated automatic fix cycles.
