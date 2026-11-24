---
title: "Use a turntable drag in the model viewer"
state: closed
author: keenan
created: 2026-11-24T23:03:03Z
labels:
  - web
assignees:
  - keenan
---
The model viewer currently commits each drag to one screen axis after a few pixels. That stops roll, but it also means a diagonal drag cannot both spin the model sideways and tip it over, and there is no gesture that continuously spins a tipped model in place.

Change the drag to a turntable:

- Horizontal pointer movement spins the model about its own up axis, so the side facing the reader follows the pointer.
- Vertical pointer movement tips the model about the screen's horizontal axis.
- The two mix in one diagonal drag without introducing roll. The model's up axis must stay in the plane the reader sees as vertical.

The snap views, orientation cube and diff-pair sync stay as they are.

Acceptance: a horizontal drag spins without changing tilt; a vertical drag tips without spinning; a diagonal drag does both without roll; the model can be carried over the top; the orientation cube follows the turn.
