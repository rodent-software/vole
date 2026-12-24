---
title: "Fix mobile web UI overflow and code views"
state: merged
author: keenan
base: main
head: ac12ed2bdf3b63d1a9bd893b713b97e7339421d2
head_ref: fix-mobile-web-ui
closes:
  - 01MAK97TH9GJ1JED4TSK5D1BCA
created: 2026-12-24T05:58:26Z
merged_base: 7c40415e37940f6f168fcdba0d4bc47904c74c34
merged_head: f1b3ae0d0108636fb9f55c6ac065493d80a36363
merged_by: keenan
merged_at: 2026-12-24T06:26:14Z
---
Fixes the mobile layout problems found on the public forge at 390×844 and 320×568.

Changes:
- Hidden tooltip pseudo-elements no longer contribute to layout width. On narrow screens tooltips render as a fixed card inside the viewport, which also stops the search palette from being shifted off-screen on affected pages.
- Page-level horizontal overflow is clipped (`overflow-x: clip`) and text-size adjustment is pinned to 100%, keeping the mobile layout viewport at the device width so pinch zoom does not settle at the wrong width when zooming back out. Inner code and table scrollers keep their own horizontal scroll.
- The file tree starts collapsed above code/commit/change-file panes on mobile, and its header is a button so it can be opened; it starts open on wider screens.
- Code views scroll horizontally instead of wrapping: diff cells use `white-space: pre` inside a horizontally scrolling card (with a sticky file header), and code search snippets scroll in their own wrapper.
- Commit lists (History, file history, change Commits, Compare results) use the existing mobile-card table layout.
- Single-column directory and search-file tables no longer inherit the 34rem panel table width; blame drops the wide minimum and narrows its commit column on mobile.
- Blob tab actions and code tab bars wrap on narrow phones.
- Long inline code in Markdown wraps instead of widening the page; commit bodies wrap and full SHA links break on narrow screens.
- The Compare form separator is hidden on mobile, and home/repo grids use shrinkable `minmax(0, 1fr)` tracks.
- Added stylesheet/template regression tests for horizontal-scrolling code views, viewport clipping, and the mobile markup.

Verification:
- `vole workflow check`
- `vole workflow run verify --memory 4G --cpus 4` (all format, vet, builds, licenses, govulncheck, scripts, links, CLI reference, docs, and race tests passed)
- Local throwaway instance checked with Chromium mobile emulation at 390px and 320px: no page-level overflow in the audited views, diffs/search lines scroll horizontally, commit cards render as cards, and the file tree toggles above content.
