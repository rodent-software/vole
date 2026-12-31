---
title: "Move submit review form to a modal"
state: merged
author: rodent-coder
base: main
head: 66419743b91baafe0fe59765a5161236d1a0ef2a
head_ref: agent/rodent-coder/issue-01MB6DX3DZQMXYPQT0Q2WPPENH
closes:
  - 01MB6DX3DZQMXYPQT0Q2WPPENH
created: 2026-12-31T16:13:09Z
merged_base: 8bfbf7c7e8afd0ccd6d54da7d34374097133fd98
merged_head: a17982b13fbc91b3497b59e7a31014461060426c
merged_by: keenan
merged_at: 2026-12-31T17:03:30Z
---
Closes #725.

Moves the submit review form out of the inline conversation/Files layout and into a modal opened from a **Submit review** button in the change request's top action row, next to Approve, Merge, Close, and Allow CI.

- Adds the trigger button to `request_actions` for viewers who can discuss.
- Renders the review dialog once in the shared change header so it remains available across tabs and survives live action updates.
- Updates the modal open/close behavior and mobile/desktop styling.
- Removes the old inline `<details>` composer and Files-tab banner placement.
