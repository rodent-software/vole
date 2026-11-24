---
title: "Use a turntable drag in the model viewer"
state: merged
author: keenan
base: main
head: f865b269cec588f02dc39892e053d19a463896d5
head_ref: model-view-turntable
closes:
  - 01M87WRSQ1K6QT0FB17PY9EGFH
created: 2026-11-24T23:05:28Z
merged_base: d4764b08e9d56c48ff2bf2c8e8d6247e70f2d3e3
merged_head: f865b269cec588f02dc39892e053d19a463896d5
merged_by: keenan
merged_at: 2026-11-24T23:19:10Z
---
## Summary

Replace the per-gesture axis lock with a turntable drag.

- Horizontal movement spins the model about its own up axis, so the side facing the reader follows the pointer.
- Vertical movement tips it about the screen's horizontal axis.
- The two mix in one diagonal drag without roll; the model can be carried over the top and stays upside down with no pole.
- The snap views and the orientation cube continue to follow the same turn.

## Verification

- `vole workflow check`
- `vole workflow run verify`
- `CGO_ENABLED=0 go test ./...`
- Manual browser drag test: horizontal, vertical and diagonal drags all move the orientation cube; the active view clears on drag.
