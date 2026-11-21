---
title: "Remove the generated agents page"
state: closed
author: keenan
created: 2026-11-21T15:29:38Z
assignees:
  - keenan
---
`docs/agents.md` is a generated copy of the text `vole guide` prints. Keeping it
means a second surface to regenerate, a documentation page to keep in the site
nav, and a CI step that compares it with the binary, all for the same rules.

Remove the page and the machinery that exists only to produce it. `vole guide`
remains the single source, and the prose lives in `cmd/vole/guide.go` as before.

Scope:

- Delete `docs/agents.md` and the `vole guide --markdown` flag.
- Remove the generator, the test that compares the page, and the verify step.
- Drop the page from `mkdocs.yml`, `docs/llms.txt`, and the docs that mention
  regenerating it.

Acceptance criteria:

- `vole guide` prints the same rules; `vole guide --markdown` is unknown.
- No page, nav entry, or CI step refers to `docs/agents.md`.
- `docs/cli.md` is regenerated and the Markdown links check passes.
