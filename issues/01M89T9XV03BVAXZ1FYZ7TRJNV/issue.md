---
title: "Sync zoom between the two sides of a model diff"
state: closed
author: keenan
created: 2026-11-25T16:58:28Z
labels:
  - bug
  - web
assignees:
  - keenan
---
The 3D viewer shares a turn between the two models of a diff, but not the camera distance. Zooming one side with the wheel, a pinch, or the + and − buttons leaves the other where it was, so a linked pair no longer shows the same view.

When Sync is on, a zoom on either side should apply to both. That includes the reset button, which reframes both sides, and a side that finishes loading after the other has already been zoomed. Sync off should leave each side independent.
