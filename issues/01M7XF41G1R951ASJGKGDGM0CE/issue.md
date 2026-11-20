---
title: "Name one vole on PATH in the contributor docs and let vole version identify a source build"
state: closed
author: keenan
created: 2026-11-20T21:52:07Z
assignees:
  - keenan
---
Contributor docs tell readers to build `./vole` into the checkout and invoke it by
relative path. That leaves two copies of the same program in play: the checkout's
copy and the installed `vole` used for forge operations, and no way to tell which
one a command ran.

`vole version` cannot settle it today. `cmd/vole/main.go` hardcodes
`var version = "0.2.0"`, and the release workflow stamps the same string from the
tag, so a build from the source tree and a packaged release print identical
output. A stale checkout binary is indistinguishable from a current one.

Scope:

- Name a single `vole` on `PATH` in AGENTS.md, CONTRIBUTING.md, DEVELOPMENT.md,
  and the published docs. The source-build path installs with `go install`
  instead of writing a binary into the checkout.
- Make `vole version` identify the build it is: the stamped tag for a package or
  release build, and `<version>-devel+<revision>` for a build from the source
  tree, with `.dirty` when the checkout has uncommitted changes.
- Regenerate `docs/cli.md` and cover both shapes with tests.

Acceptance criteria:

- `grep -rn './vole ' *.md docs` finds no command examples, only package file
  names such as `./vole_0.2.0-1_amd64.deb`.
- `go install -tags libsqlite3,sqlite_fts5 ./cmd/vole && vole version` prints a
  `-devel` version that names the revision.
- A build with `-ldflags "-X main.version=<tag>"` prints exactly `<tag>`.
- `vole help --markdown` matches `docs/cli.md`.
