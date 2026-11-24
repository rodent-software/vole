---
title: "Replace the model viewer's view buttons with an orientation cube"
state: merged
author: keenan
base: main
head: d4764b08e9d56c48ff2bf2c8e8d6247e70f2d3e3
head_ref: model-view-cube
closes:
  - 01M87VH3PGCSZ3HJSY6NVGMH4T
created: 2026-11-24T22:50:45Z
merged_base: 7178cad6da30afd446141ea1fa25849ff4a1e176
merged_head: d4764b08e9d56c48ff2bf2c8e8d6247e70f2d3e3
merged_by: keenan
merged_at: 2026-11-24T23:01:57Z
---
## Summary

Replace the model preview's Front/Top/Right text row with a six-face CSS 3D orientation cube.

- The cube shows the model axes as the main camera sees them and follows drags, snap views, reset, zoom/pan and diff-pair sync.
- All six faces are available: front, back, left, right, top, bottom. Clicking a face uses the existing `turnTo`/`viewTurn` path.
- The visible cube faces are decorative pointer targets; a visually hidden, focus-revealed six-button list is the keyboard and screen-reader control.
- The cube is plain CSS 3D with the existing theme variables. It adds no dependency and no extra WebGL context.
- The cube replaces the old bottom-left view row. Diff viewers keep their own cube and linked viewers still turn together.

## Verification

- `vole workflow check`
- `vole workflow run verify`
- `CGO_ENABLED=0 go test ./...`
- Manual browser check: default isometric cube, Front/Top/Right face clicks, hidden-list Back/Left/Bottom/Front clicks, active state, focus reveal, and the cube matrix following the model turn.
