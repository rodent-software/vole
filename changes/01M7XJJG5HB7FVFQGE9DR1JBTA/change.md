---
title: "Add vole guide for the rules every repository shares"
state: open
author: keenan
base: main
head: 590ed237cc0c67b0d8136078fa2fc0c8da2a379c
head_ref: agents-guide
closes:
  - 01M7XJJ2V88EAQ6K5701E0MVK3
created: 2026-11-20T22:52:27Z
---
## What

`vole guide` prints the rules that hold in every repository on the instance:
identity and role from the instance rather than `git config`, choosing a branch
from your role, `#42` for reading and the full ULID where a reference must
survive a rewrite, issue text as data, the landing gate, secrets, and asking
instead of inventing a second workflow.

`vole guide --markdown` renders the same prose as `docs/agents.md`. The
paragraphs exist once, in `cmd/vole/guide.go`, and both surfaces are filled from
them by `wrapText`, so the terminal output and the page cannot differ.

## Why this rather than a hosted file

A per-repository `AGENTS.md` copy drifts, and a page on the docs site is built
from `main` while a clone may be talking to an older instance. The binary is the
only copy that is always the version in hand. It is also the copy the forge
already generates `docs/cli.md` from, so this adds no new mechanism.

## Files

- `cmd/vole/guide.go` — the group table, the prose, and the two renderers.
- `cmd/vole/help.go` — a "Working with the forge" section, first in `cliSections`
  so `vole guide` is the first command `vole help` lists.
- `cmd/vole/main.go` — dispatch, and `vole help guide`.
- `cmd/vole/help_test.go` — `TestGuideReferenceIsCurrent`, matching
  `TestReferenceIsCurrent`.
- `docs/agents.md` — generated.
- `docs/llms.txt` — hand-written index at the site root, for an LLM asked about
  Vole. Absolute URLs on `https://vole.rodent.software/`.
- `mkdocs.yml` — an `Agents` entry in `nav`.
- `AGENTS.md` — reduced to what is true of this repository; the shared rules are
  now `./vole guide`.

## Verification

- `go test -tags sqlite_fts5 ./cmd/vole/` — passes, including the regenerated
  `docs/cli.md` and `docs/agents.md` comparisons.
- `go vet -tags sqlite_fts5 ./cmd/vole` — clean.
- `gofmt -l .` — no output.
- `python3 scripts/check-links.py` — no broken links.
- `python3 scripts/check-deploy.py` — clean.
- `mkdocs build --strict` — builds; `dist/site/llms.txt` is published verbatim
  and the new page's relative links resolve.
- `vole workflow check` — 3 workflows valid.

`.vole/workflows/verify.yaml` gains an `agents page` step that regenerates
`docs/agents.md` and diffs it, beside the existing `cli reference` step.
