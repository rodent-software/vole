---
title: "Introduce Vole at a glance in the README"
state: closed
author: keenan
base: main
head: 1c20ba9416959daad022c71ff3a9f4534213cb75
head_ref: readme-landing-page
closes:
  - 01MAD6JY418EHNAP4S4DC8D7J7
created: 2026-12-21T21:09:41Z
---
[Preview the README](https://rodent.software/vole/blob/1c20ba9416959daad022c71ff3a9f4534213cb75/README.md?preview=1)

The README now leads with what a team gets from Vole and why its project history travels with the code. Readers can reach installation, the quickstart, and a real change request above the first image.

The page keeps the product collage, a review screenshot, and links to four team guides. The Git walkthrough and setup instructions are left to the documentation. A short hosting section explains the separate CI runner and which data stays on the server.

## Verification

- Checked the rendered README at 320, 390, and 1280 pixels. Both images and their alternative text appear, and the page fits each width.
- All 12 distinct public links returned HTTP 200. The internal links, instance data anchor, strict docs build, Markdown rendering tests, `git diff --check`, and `vole workflow check` passed.
- The local Paca workflow passed all steps through the documentation build from a standalone clone. The final commit also passed the focused rendering tests after a wording change to preserve the review image’s alt text.

## Existing test failure

The race suite on this branch failed only in `TestDocumentationThemePaletteMatchesStandardTheme`. It reads `docs-theme/assets/docs.css`, which the base commit removed. The same failure reproduced on unmodified `main` at `0b7cec5b` and in the [previous CI run](https://rodent.software/vole/runs/01MAD6ZDKZ7ZJK7KXT43CFGD2F).
