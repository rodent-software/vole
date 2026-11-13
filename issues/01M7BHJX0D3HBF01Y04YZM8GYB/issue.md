---
title: "Docs site renders indented fenced code as inline code"
state: closed
author: keenan
created: 2026-11-13T22:48:51Z
labels:
  - bug
assignees:
  - keenan
---
The docs site renders several fenced code blocks as one long inline code pill:
the language token and every command run together, for example
`sh vole workflow check vole workflow list` on the Workflows page.

## Cause

Those spots nest a fenced block inside an ordered list item, indented by three
spaces. That is valid CommonMark, and the forge's goldmark renders it correctly,
but the site builds with Python-Markdown's `fenced_code`, which only recognizes a
fence that starts at the left margin. Anything else is parsed as an inline code
span. Python-Markdown also needs four spaces to attach a block to a list item, so
unindenting the fence alone is not enough.

## Affected pages

- `docs/workflows.md` — "Add your first workflow", steps 1-4.
- `docs/deploy/runner.md` — "Create a runner with cloud-init", steps 1-3.
- `docs/operations.md` — "Back up an instance" and "Restore an instance".
- `docs/packaging.md` — "Upgrading", steps 1-4.

## Acceptance criteria

- Every fenced block in `docs/` renders as a highlighted code block, not inline
  code, in `mkdocs build --strict` output.
- The site keeps the pinned Markdown toolchain; no new dependency.
- `DEVELOPMENT.md` tells a contributor why a fence indented under a list item
  breaks, so the pattern is not reintroduced.

The fix numbers each procedure's steps with headings, the idiom
`docs/quickstart.md` already uses, and keeps the fence at the left margin.
