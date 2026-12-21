---
title: "Expand the command palette to repositories, accounts, and releases"
state: closed
author: keenan
created: 2026-12-21T05:53:27Z
labels:
  - web
assignees:
  - keenan
---
The command palette only searches issues, changes, and comments. Repositories, accounts, and releases are missing from the global jump surface.

Acceptance criteria:
- Include readable repositories, accounts, and release tags in palette results alongside existing issue, change, and comment results.
- Keep visibility rules: private repositories the viewer cannot read are absent.
- Results retain keyboard navigation, grouping, and clear context labels.
- Add tests for each new result kind and visibility.
