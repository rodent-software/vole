---
title: "Replace the model viewer's view buttons with an orientation cube"
state: closed
author: keenan
created: 2026-11-24T22:41:23Z
assignees:
  - keenan
---
The 3D model preview currently has a row of text buttons for Front, Top and Right views. Replace that row with a small CSS 3D orientation cube.

Acceptance criteria:

- A cube in the bottom-left of the viewer shows the model axes as the main camera sees them; it follows drags, snap views, reset, zoom/pan and diff-pair sync.
- All six faces are available: front, back, left, right, top, bottom. Clicking a face animates to that view using the existing `turnTo` path.
- Cube faces are real buttons with accessible names, and keyboard focus works. The cube does not remove the ability to reach every view without a pointer.
- The cube uses the existing theme variables and needs no new dependencies or WebGL context.
- The old Front/Top/Right text row is removed; the cube replaces it in the same bottom-left corner.
- Diff pages keep working: each viewer's cube follows its own model, and linked viewers turn together.
