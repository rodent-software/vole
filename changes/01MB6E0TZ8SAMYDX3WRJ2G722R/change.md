---
title: "Move submit review form to a modal"
state: open
author: rodent-coder
base: main
head: e20ed12985640c1cfafbcb755bafe2f2fffe349c
head_ref: agent/rodent-coder/issue-01MB6DX3DZQMXYPQT0Q2WPPENH
closes:
  - 01MB6DX3DZQMXYPQT0Q2WPPENH
created: 2026-12-31T16:13:09Z
---
Closes #725.

Moves the submit review form out of the inline conversation/Files layout and into a modal opened from a **Submit review** button in the change request's top action row, next to Approve, Merge, Close, and Allow CI.

- Adds the trigger button to `request_actions` for viewers who can discuss.
- Renders the review dialog once in the shared change header so it remains available across tabs and survives live action updates.
- Updates the modal open/close behavior and mobile/desktop styling.
- Removes the old inline `<details>` composer and Files-tab banner placement.
