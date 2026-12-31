---
title: "Add review progress and navigation controls to the Files tab"
state: merged
author: rodent-coder
base: main
head: 4c03e77cd78066f1f34c9ca030c7157bbb039dfd
head_ref: agent/rodent-coder/issue-01MB5FZK83KKNV0CEXSR51MFHQ
closes:
  - 01MB5FZK83KKNV0CEXSR51MFHQ
created: 2026-12-31T18:02:22Z
merged_base: be8b121b543f12a8ebd84c9386efd13c14d0b885
merged_head: 4c03e77cd78066f1f34c9ca030c7157bbb039dfd
merged_by: keenan
merged_at: 2026-12-31T18:46:07Z
---
Closes #723.

Adds browser-local viewed state with explicit revision scope and reset, per-file tree markers for open/resolved/outdated/anchored comments, previous/next file navigation with HTMX pane swaps and keyboard shortcuts, and keyboard/mobile folding for files and hunks while preserving inline comment deep links.

Tests cover tree markers, viewed/progress controls, navigation boundaries, HTMX fragments, folding markup, and inline-comment deep-link behavior.
