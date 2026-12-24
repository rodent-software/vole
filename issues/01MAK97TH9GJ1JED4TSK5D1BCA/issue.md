---
title: "Fix mobile web UI overflow, code views, and table layouts"
state: closed
author: keenan
created: 2026-12-24T05:44:01Z
labels:
  - bug
  - web
assignees:
  - keenan
---
The public forge has several mobile layout failures found at 390×844 and 320×568:

- Hidden tooltip pseudo-elements (`.help::after`, `.contributors .contrib-stat::after`) create page-wide horizontal overflow on the home page, repository overviews, and change pages at 320px. On affected pages the search palette is also shifted off the right edge, and focused contributor tooltips are clipped.
- The code browser, commit, and change-files views put the 260px file tree before the main content on mobile, pushing code/diffs below the fold and duplicating directory listings on tree/source views.
- Tables that are not mobile cards are forced to `min-width: 34rem` inside panels: commit history, file history, change commits, compare results, directory listings, and code search file results are clipped or have phantom horizontal scroll. Blame uses `min-width: 40rem` and its 16rem metadata column leaves little room for code.
- Narrow-phone overflows: blob tab actions at 320px, long inline code in release notes and the Paca overview, the full commit SHA on commit pages, and the home grid `1fr` tracks widening the main column.
- The Compare form's `…` separator lands on its own row.
- Code views should scroll horizontally rather than wrap: diff code currently uses `pre-wrap` + `word-break`, and code search lines wrap too.

Acceptance criteria:
- No page-level horizontal overflow at 390px or 320px in the audited public views.
- Code views (blob, diff, blame, code search lines) scroll horizontally for long lines; prose/markdown inline code wraps instead of widening the page.
- On mobile the file tree starts collapsed above code/diffs so content is visible immediately while the tree stays reachable.
- Commit/history tables render as mobile cards; directory and search-file tables do not force a wide single-column table.
- Mobile tooltips display within the viewport and hidden tooltips do not affect layout.
