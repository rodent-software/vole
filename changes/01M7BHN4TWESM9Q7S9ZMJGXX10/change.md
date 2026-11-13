---
title: "Keep procedure code blocks at the left margin"
state: merged
author: keenan
base: main
head: 6d574becea8dcf72139479270da7c417ec5330de
head_ref: docs/fenced-code-rendering
closes:
  - 01M7BHJX0D3HBF01Y04YZM8GYB
created: 2026-11-13T22:50:05Z
merged_base: a01724266be31c99cf2bb9f63d1a324ddf6ff6fa
merged_head: 6d574becea8dcf72139479270da7c417ec5330de
merged_by: keenan
merged_at: 2026-11-13T22:52:30Z
---
Four procedure pages rendered their code blocks as one inline code span, with the
language token and every command joined: the Workflows page showed
`sh vole workflow check vole workflow list` as a pill.

Those spots nested a fenced block inside an ordered list item, indented by three
spaces. That is valid CommonMark and the forge's goldmark renders it correctly,
but the site builds with Python-Markdown's `fenced_code`, which only recognizes a
fence that starts at column 0 and falls back to inline code otherwise.
Python-Markdown also needs four spaces to attach a block to a list item, so
unindenting the fence alone would have left the steps detached from their list.

## What changed

- `docs/workflows.md`, `docs/deploy/runner.md`, `docs/operations.md`, and
  `docs/packaging.md` now number each procedure's steps with `###` headings and
  keep the fence at the left margin, the idiom `docs/quickstart.md` already uses.
  Prose that explained a block stays with its step.
- `DEVELOPMENT.md` records the constraint under "Update documentation", because
  the source is valid CommonMark and passes every other renderer.

No new dependency: the pinned Markdown toolchain and the theme are unchanged.

## Verification

- `./vole workflow check` — ok: 3 workflow(s).
- `./vole workflow run verify` — passed in the container, including the docs
  step (`mkdocs build --strict`) and the race test suite.
- Built the site and scanned every page for an inline `<code>` span that spans
  lines or carries a language token: none remain. Each converted block renders
  as a highlighted `.codehilite` block inside its section.

Closes #283.
