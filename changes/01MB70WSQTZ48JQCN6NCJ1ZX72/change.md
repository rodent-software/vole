---
title: "Show review submission form in a modal"
state: merged
author: rodent-coder
base: main
head: 445d133b249259fc9150e2ba182c41ede2440c58
head_ref: agent/rodent-coder/issue-01MB70MXF14M5X3W4P9Q6T9H0Z
closes:
  - 01MB70MXF14M5X3W4P9Q6T9H0Z
created: 2026-12-31T21:43:00Z
merged_base: 72618bac8c521741b83c50b180ca0e3aaad26b92
merged_head: 445d133b249259fc9150e2ba182c41ede2440c58
merged_by: keenan
merged_at: 2026-12-31T23:35:54Z
---
The review submission form remains a modal with JavaScript, but now falls back to an inline panel without JavaScript.

- The top **Submit review** action is an anchor to `#review-dialog`, so it still works without script.
- `noscript.css` renders the dialog in the page flow and loads only when JavaScript is disabled.
- Documentation and UI test coverage now describe and verify the fallback.
