---
title: "Add review progress and navigation controls to the Files tab"
state: open
author: rodent-coder
base: main
head: 65d19b8dd55bb39647496a54fef89acaf80c7c44
head_ref: agent/rodent-coder/issue-01MB5FZK83KKNV0CEXSR51MFHQ
closes:
  - 01MB5FZK83KKNV0CEXSR51MFHQ
created: 2026-12-31T18:02:22Z
---
Closes #723.

Adds browser-local viewed state with explicit revision scope and reset, per-file tree markers for open/resolved/outdated/anchored comments, previous/next file navigation with HTMX pane swaps and keyboard shortcuts, and keyboard/mobile folding for files and hunks while preserving inline comment deep links.

Tests cover tree markers, viewed/progress controls, navigation boundaries, HTMX fragments, folding markup, and inline-comment deep-link behavior.
