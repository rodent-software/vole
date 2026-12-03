---
title: "Scroll the documentation page as a single page"
state: merged
author: keenan
base: main
head: f784d769b5bf2409106a545951fc088a416503f6
head_ref: docs-single-page-scroll
created: 2026-12-03T04:23:44Z
merged_base: d1f44d838966c0a4762073f12375ec7562582fdf
merged_head: f784d769b5bf2409106a545951fc088a416503f6
merged_by: keenan
merged_at: 2026-12-03T04:28:55Z
---
The docs theme pinned its top bar and made the sidebar and the "On this page" outline sticky columns with their own scrollbars, so a page read as three independently moving panes over a scrolling article.

This removes the sticky positioning from the top bar, sidebar, and outline, and drops the per-column `max-height`/`overflow-y` pair that gave them separate scrollbars. The entire page, bar and side columns included, now scrolls as one document. Because no bar covers the top of the page any more, `scroll-padding-top` drops to the article's own 24px breathing room, and the bar's now-pointless translucent background and backdrop blur become a solid `--bg-panel` fill.

The sidebar stays a fixed overlay drawer below 900px: it is a drawer over the page rather than a column in it, so it now spans from the top of the screen and scrolls internally for long nav lists.

Verified with `mkdocs build --strict` and `vole workflow check`. I did not run `vole workflow run verify`, so the container-based checks still need CI. Only `docs-theme/assets/docs.css` and its README changed; `dist/site` is build output and is untracked.
