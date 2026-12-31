---
title: "Show review submission form in a modal"
state: open
author: rodent-coder
base: main
head: 99276088ac81bbca396de410425782d4713c6ec8
head_ref: agent/rodent-coder/issue-01MB70MXF14M5X3W4P9Q6T9H0Z
closes:
  - 01MB70MXF14M5X3W4P9Q6T9H0Z
created: 2026-12-31T21:43:00Z
---
Closes #737.

- Render the review submission form as a `<dialog class="review-dialog">` modal.
- Add a **Submit review** button with the staged comment count to the change request top actions.
- Wire open/close behavior, backdrop dismissal, and preserve modal state across draft panel refreshes.
- Update documentation and UI test coverage.
