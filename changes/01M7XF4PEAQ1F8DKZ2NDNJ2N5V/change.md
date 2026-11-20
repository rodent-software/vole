---
title: "Name one vole on PATH in the contributor docs and let vole version identify a source build"
state: merged
author: keenan
base: main
head: 0d8a8c55a8fa7b31abc0c17c2e60b3011ac797f2
head_ref: docs/single-vole-cli
closes:
  - 01M7XF41G1R951ASJGKGDGM0CE
created: 2026-11-20T21:52:29Z
merged_base: 1b1571bb64dc9bec50d6ec1bfbd15ad418927ba4
merged_head: 0d8a8c55a8fa7b31abc0c17c2e60b3011ac797f2
merged_by: keenan
merged_at: 2026-11-20T22:22:50Z
---
Contributor docs pointed at a binary built into the checkout (`./vole`) and
invoked it by relative path. Since `vole` is also the tool used for forge
operations on this repository, that left two copies of the same program in the
working set with no way to tell which one ran. `vole version` could not help:
`main.version` defaulted to `0.2.0` and the release workflow stamped `0.2.0` from
the tag, so a stale checkout build and a packaged release printed the same line.

What changed:

- `vole version` now identifies its build. A release or package build prints the
  stamped tag unchanged. A build from the source tree prints
  `<sourceVersion>-devel+<revision>`, and appends `.dirty` when the checkout had
  uncommitted changes at build time. The revision and dirty flag come from Go's
  build-info VCS stamping, the same mechanism `server/integration_test.go` already
  uses to recover build tags.
- `main.version` starts empty so a source build cannot claim a release number;
  `sourceVersion` holds the last release in the tree. `RELEASING.md` says to bump
  it in the tagging commit.
- AGENTS.md, CONTRIBUTING.md, DEVELOPMENT.md, docs/install.md, and
  docs/conventions.md name one `vole` on `PATH`. The source-build path uses
  `go install -tags ...`, and "rebuild `./vole`" is gone.
- `docs/cli.md` is regenerated, and `cmd/vole/version_test.go` covers the stamped
  and source-build shapes.

Verification:

- `gofmt -l .`, `go vet ./...`, `go build ./...`: clean.
- `go test -tags sqlite_fts5 ./cmd/vole`: pass.
- `scripts/check-links.py`: pass. `vole workflow check`: pass.
- `vole help --markdown` matches `docs/cli.md`.

Not run, and why:

- `go install -tags libsqlite3,sqlite_fts5 ./cmd/vole` fails on this machine
  because `libsqlite3-dev` is not installed (`sqlite3.h: No such file or
  directory`); the checks above used `-tags sqlite_fts5`. The tagged build and
  tagged test suite still need a run where the headers are present.
- `vole workflow run verify` was not run, so the container-based verification,
  license and vulnerability scans, package builds, and race suite are unrun for
  this change.
