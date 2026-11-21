---
title: "Remove the generated agents page"
state: merged
author: keenan
base: main
head: 6d549f952bf2cd6cdf107465a6c84fef047903ff
head_ref: remove-agents-doc
closes:
  - 01M7ZBMD6JARA1J0CF6WRJ96BH
created: 2026-11-21T15:30:00Z
merged_base: f4c2aa8375f20364cf5e8f8d1e2449c3f02fb372
merged_head: 8cdf2f6be923b2d9beee20a36914be5545bd993f
merged_by: keenan
merged_at: 2026-11-21T15:36:47Z
---
`docs/agents.md` duplicated the text `vole guide` prints. That bought a second
surface to regenerate, a page to keep in the site nav, and a CI step that
compared the page with the binary, all for the same rules. This removes the page
and the machinery that existed only to produce it, leaving `vole guide` as the
single source with its prose in `cmd/vole/guide.go`.

Implementation:

- Deleted `docs/agents.md` and the `vole guide --markdown` flag, including
  `renderGuideMarkdown` and its repository-specific prose and stub.
- Removed `TestGuideReferenceIsCurrent` and the `agents page` verify step.
- Dropped the page from `mkdocs.yml`, `docs/llms.txt`, `AGENTS.md`,
  `DEVELOPMENT.md`, and the `see` links in the CLI reference.
- Regenerated `docs/cli.md`.

Verification:

- `go build ./cmd/vole` and the generated-reference test pass.
- `python3 scripts/check-links.py` passes.
- `vole workflow check` passes.
- The full package test suite needs `libsqlite3,sqlite_fts5`, and this machine
  lacks `sqlite3.h`, so I could not run it locally. CI covers it.

Closes #344.
