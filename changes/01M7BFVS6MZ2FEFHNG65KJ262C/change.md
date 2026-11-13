---
title: "Give the docs a fixed shell and a link to the source repository"
state: merged
author: keenan
base: main
head: a01724266be31c99cf2bb9f63d1a324ddf6ff6fa
head_ref: docs/theme-shell
closes:
  - 01M7BFSKAGRTZB63PREZ6WQQN9
  - 01M7BFSY8120ZV88S9WVVDHFTK
created: 2026-11-13T22:18:45Z
merged_base: fbc5c5b9c89293eb2d090cc966f11896b957eb5a
merged_head: a01724266be31c99cf2bb9f63d1a324ddf6ff6fa
merged_by: keenan
merged_at: 2026-11-13T22:20:57Z
---
Two docs-theme changes, one commit each: the site's shell stops scrolling as a
document (#279), and the site finally links back to the repository (#280).

## Why

The top bar was `position: sticky` over a translucent background with
`backdrop-filter: blur(8px)`. The bar's box never moved, but the article kept
painting through it, so on a long page the bar looked like it was scrolling with
the text — and a blurred backdrop on a fixed element is the least reliable
compositing path in Firefox. The sidebar and table of contents depended on the
same `sticky` trick. The fix is not a stronger `sticky`: it is to stop scrolling
the document at all.

The site also had no route back to the code. `index.md` told a reader to use
`DEVELOPMENT.md` and `CONTRIBUTING.md` "in the source repository" without naming
it, and no page linked to `rodent.software/vole`.

## What changed

`docs-theme/assets/docs.css`

- `body` is one viewport tall with `overflow: hidden`; the document has no scroll
  range. `html`'s `scroll-padding-top` moves to the pane that now scrolls.
- `.layout` is full height with `align-items: stretch`; `.content`, `.sidebar`,
  and `.toc` each get `overflow-y: auto` and `overscroll-behavior: contain`.
  `position: sticky` is gone from both columns.
- `.topbar` is `position: fixed` with an opaque `--bg-panel` background; the
  `color-mix` translucency and `backdrop-filter` are removed, so nothing can be
  drawn inside the bar.
- The footer is now styled for the article column instead of the page width.
- A `@media print` block undoes the shell: one viewport of a long article is not
  a printed page.
- New `.topbar-link` for the source link, with the icon dropped below 640px and
  the word kept.

`docs-theme/base.html`

- The `<footer>` moves inside `<main class="content">`, so it travels with the
  text instead of occupying a band below a frame that no longer ends.
- The top bar renders a `Source` link from `config.repo_url`, guarded so a
  missing setting just omits the link.

`mkdocs.yml` sets `repo_url` and `repo_name`; `docs/index.md` links its "Work on
Vole itself" sentence; `docs-theme/README.md` records why the shell is a frame
and what a new scrollable region owes it.

## Verification

Layout measured with Playwright, Chromium 151 and Firefox 1538, against
`mkdocs serve --watch-theme`:

- `configuration/` at 1280x800 scrolled to 900: `documentElement.scrollHeight -
  innerHeight == 0`, `.topbar` top `0`, `.content` top `46` with `scrollTop 900`.
  Identical in both engines.
- The bar's band (y 0-44) is a single colour, `(52,63,68)`; border `(79,88,94)`
  at y 45; below it `(45,53,59)`. Before this change the band carried page text
  at `(65,74,76)`.
- Sidebar keeps its own scroll range (443px) independently of the article.
- `configuration/#automatic-https-with-acme` leaves the heading at y 70 —
  pane top 46 plus its 24px `scroll-padding-top`.
- Mobile 390x844: no document scroll, no horizontal overflow, article pane
  scrolls, navigation drawer still slides in at `top: 46` and scrolls itself.
- `PageDown` after clicking the article scrolls the pane (638px Chromium,
  692px Firefox).
- Footer sits at content width (672px) and lands flush with the pane's bottom.
- Print media: bar and columns `display: none`, `.content` overflow `visible`,
  full article height.
- Every page, including `404.html`, renders the source link; with `repo_url`
  removed the build still succeeds without it.

Checks run: `mkdocs build --strict`, `scripts/check-links.py`,
`vole workflow check` (`ok: 3 workflow(s)`), `vole workflow run verify`
(`ok: 1 job(s)`).
