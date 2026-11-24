---
title: "Keep a 3D model's turn on one axis, snap to named views, and link the two sides of a diff"
state: closed
author: keenan
created: 2026-11-24T18:26:22Z
labels:
  - web
assignees:
  - keenan
---
The 3D preview (`server/web/static/models/model-viewer.js`) turns a model as a
free trackball: every pointer move composes a rotation about the screen's own
right and up axes. Nothing tracks the model's up, so every diagonal drag adds a
little roll that was not asked for, and after a couple of drags there is no
gesture that spins the part in place. There is also no way to say "show me the
front", and on a diff the before and after viewers are independent, so two
copies of the same part drift to different angles and cannot be compared.

Three changes, all in the viewer:

- **One axis per gesture.** The first few pixels of a drag pick the dominant
  axis and the rest of the drag stays on it, so a mostly horizontal drag cannot
  tilt the model.
- **Front, Top and Right views.** Buttons put a named side of the model toward
  the reader, so there is a known angle to return to that is not the import
  pose. The camera stays put and the model turns to meet it.
- **Linked diff panes.** Two viewers in one `.media-diff` turn together, and a
  Sync button unlinks them for a reader who wants each side at its own angle.

Acceptance: a horizontal drag leaves the model's tilt unchanged; the three
views are reachable by pointer and named for a screen reader; the two models in
a change request keep the same orientation as either is dragged, and Sync stops
and restarts that without moving either model unexpectedly.
