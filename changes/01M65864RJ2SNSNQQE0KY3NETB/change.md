---
title: "Remove the retired UI plan"
state: merged
author: keenan
base: main
head: 7defd797e7f48d340b6986f925be59f853733714
head_ref: remove-ui-plan-doc
created: 2026-10-30T01:53:28Z
merged_base: 258ed80130fea4f1e0877f9dbb1b093d47430556
merged_head: 7defd797e7f48d340b6986f925be59f853733714
merged_by: keenan
merged_at: 2026-10-30T01:54:44Z
---
`docs/ui-plan.md` is working notes from the first pass at the web surface. The
rules in it that still apply have already moved into `AGENTS.md` — the copy
guidance a contributor is told to follow now lives there, and nothing points at
the plan except the package comment in `server/web/web.go`. Keeping the file
means keeping a second, older answer to questions like how a page should read,
next to the one the repository actually enforces.

- Deletes `docs/ui-plan.md`.
- Drops the pointer to it from the `web` package comment, which otherwise still
  describes the file layout correctly.
- No code changes; nothing reads the file at build, test, or run time.

Checks: `vole workflow check` and `vole workflow run verify` pass on this branch,
including the Markdown link check, so no other document links the removed file.
