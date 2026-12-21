---
title: "Improve attachment and release upload UX"
state: closed
author: keenan
created: 2026-12-21T05:53:21Z
labels:
  - web
assignees:
  - keenan
---
File upload forms lack drag-and-drop, an explicit selected-file summary, and progress feedback during larger uploads.

Acceptance criteria:
- Add a shared drop target and selected-file list for issue, comment, and release attachment inputs.
- Disable duplicate submits and show upload progress when the browser exposes upload progress events.
- Keep the native file input accessible and functional without JavaScript.
- Cover the shared script and markup with tests.
