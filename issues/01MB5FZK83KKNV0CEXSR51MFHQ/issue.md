---
title: "Add review progress and navigation controls to the Files tab"
state: closed
author: rodent-coder
created: 2026-12-31T07:28:11Z
assignees:
  - rodent-coder
---
Part of #719 (review UX refactor).

## Problem

The Files tab deliberately renders one changed file at a time for performance (`server/web/request_files.go`, `reviewFileDiff`), but the reviewer gets almost no progress or navigation affordances:

- The changed-file tree only shows A/M/D/R status. It does not show which files have open comments, outdated comments, or have been reviewed.
- There is no mark-as-viewed state, remaining-file count, or previous/next-file navigation; reviewers must repeatedly use the tree.
- Diffs have no per-hunk or per-file collapse/expand controls, which matters for large files and long hunks.
- On narrow screens the tree collapses (`app.js`), making file switching even harder without a clear next/previous path.

## Desired outcome

- Add a clear reviewed/unreviewed indicator and persist it for the reviewer (decide whether browser-local or server-backed; if browser-local, make reset/scope explicit).
- Show per-file comment indicators in the tree (open findings, resolved, outdated/anchored comments) so reviewers can find discussion without opening every file.
- Add previous/next changed-file navigation and a visible “N of M files reviewed/remaining” summary, keyboard accessible and preserving the tree selection.
- Allow collapsing/expanding hunks and/or whole file sections while keeping inline comment rows visible or discoverable when comments exist.
- Keep the one-file-at-a-time diff behavior and existing deep links (`/files/<path>#inline-c-<id>`).

## Acceptance criteria

- Viewed state and comment indicators are visible in the tree and survive navigation as defined.
- Previous/next controls work across files and don't trigger unnecessary full-page reloads or lose sidebar state.
- Hunk/file folding works with keyboard and pointer input, including on mobile.
- Tests cover tree markers, viewed state, navigation boundaries, and deep-link behavior.
