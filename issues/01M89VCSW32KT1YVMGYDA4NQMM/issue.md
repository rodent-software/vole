---
title: "The model diff preview is too short"
state: closed
author: keenan
created: 2026-11-25T17:17:30Z
labels:
  - bug
  - web
assignees:
  - keenan
---
A model diff draws each side in a fixed 320px box. In a wide two-pane diff the models are much wider than the box, so the preview is shorter than the space it occupies and the toolbar and orientation cube crowd the model.

The box should follow the viewport the way a full-width preview does, while staying a little shorter than that preview because two panes may sit side by side. It should keep a sensible minimum when the panes wrap on a narrow screen.
