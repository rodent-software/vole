---
author: keenan
created: 2026-11-26T17:16:36Z
reply_to: ""
---
Follow-up: the tap is not Vole-specific — it is the shared Rodent Software tap.
Restructured accordingly:

- `README.md` is now the Rodent Software tap with a per-project table (only
  `vole` today), shared install instructions, and an "Adding a project" section
  describing the conventions a new project follows.
- `scripts/autobump.sh` now takes a project name (`scripts/autobump.sh vole
  [v0.2.0]`) and derives the formula path (`Formula/<project>.rb`), the asset
  names (`<project>-darwin-arm64`/`-amd64`), and the base URL
  (`https://rodent.software/<project>`) from it, with `BASE_URL` as an escape
  hatch for a project that does not follow the convention.

The tap URL remains `https://rodent.software/homebrew-tap.git` (Homebrew does not
auto-resolve `rodent-software/*` to this forge; the README passes the URL
explicitly). `brew audit vole` and `brew style vole` still pass.
