---
title: "Make dense tables readable on narrow screens"
state: closed
author: keenan
created: 2026-12-21T05:53:08Z
labels:
  - web
assignees:
  - keenan
---
On phones, security, admin, release, and audit tables rely on horizontal scrolling. Long identifiers and action columns are hard to scan and compare.

Acceptance criteria:
- At narrow widths, dense tables present readable stacked rows or equivalent card rows with field labels.
- Desktop table layout is unchanged.
- Long values wrap or truncate safely and actions remain reachable without sideways scrolling.
- Verify the shared table CSS test and page markup still pass.
