---
title: "Keep the docs top bar fixed while the article scrolls"
state: closed
author: keenan
created: 2026-11-13T22:17:34Z
labels:
  - web
assignees:
  - keenan
---
The published documentation site has no fixed navigation. The top bar is
`position: sticky` and its background is 92% opaque with a `backdrop-filter`
blur, so as a page scrolls the article keeps painting through the bar. In
Firefox in particular a blurred backdrop on a fixed element composites badly,
which makes the bar read as if it were moving even when its box has not moved.
The sidebar and "On this page" column have the same weakness: they depend on
`position: sticky` inside a scrolling document.

A reader who scrolls a long page (`cli.md`, `configuration.md`, `workflows.md`)
loses the search box and the navigation, and the bar looks broken while it
happens.

## Scope

- Make the docs shell a fixed frame: the document itself never scrolls, and the
  article pane, sidebar, and table of contents scroll inside their own columns.
- Make the top bar opaque so nothing is ever drawn under it.
- Keep the page footer reachable at the end of the article.
- Keep fragment links (`#anchor`) landing below the bar rather than under it.
- Keep printing usable: a long article must print whole, not just the visible
  pane.
- Do not change the palette, typography, or the search palette.

## Acceptance criteria

- After scrolling to the end of a long page, the top bar is still at the top of
  the viewport, in both Firefox and Chromium, at desktop and mobile widths.
- The document element has no scroll range; scrolling moves the article pane.
- No page content is visible inside the top bar's 46px band at any scroll
  offset.
- Following a TOC or permalink fragment leaves the heading clear of the bar.
- The mobile navigation drawer still opens and scrolls independently.
- The article still prints in full.
