---
title: "Warn before leaving unsaved prose or settings edits"
state: closed
author: keenan
created: 2026-12-21T05:53:14Z
labels:
  - web
assignees:
  - keenan
---
Long issue, change, comment, release, and settings edits can be lost by navigating away or closing the tab. There is no dirty-state warning or draft preservation.

Acceptance criteria:
- Track edits in long-form inputs and warn on unload/navigation when there are unsaved changes.
- Do not warn after a successful form submission.
- Reset dirty state when an inline edit is cancelled or saved.
- Keep the behavior progressive so pages still work without JavaScript.
