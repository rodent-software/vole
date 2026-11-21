---
title: "Cross-compile macOS binaries by returning to the pure-Go SQLite driver"
state: closed
author: keenan
created: 2026-11-21T16:40:04Z
labels:
  - ci
  - deployment
assignees:
  - keenan
---
The release publishes only Linux binaries, so using Vole from a Mac means
building from source, which until now also needed a C compiler and SQLite
headers. That is a documentation gap rather than a supported platform.

Two things block cross-compiling from Linux:

- `internal/storage/storage.go` uses `syscall.Statfs_t.Bsize` directly, which is
  `int64` on Linux and `uint32` on Darwin, so the tree does not compile for
  `GOOS=darwin` at all.
- The SQLite driver is cgo, so a Darwin binary needs an Apple SDK and a Darwin C
  toolchain, which a Linux release runner cannot provide in a way we can
  distribute.

Move back to `modernc.org/sqlite`, the pure-Go driver this project used before
#91, and cross-compile both Darwin architectures in the release job. That
reverses the size decision in #91 deliberately: the cost is the binary growth
below, and the gain is one source tree that builds every artifact we publish
with `CGO_ENABLED=0`.

Measured with the release flags (`-trimpath -ldflags "-s -w -buildid="`):

| Build | linux/amd64 |
| --- | --- |
| `mattn/go-sqlite3` with `-tags libsqlite3` (today) | 19.3 MB per #91 |
| `mattn/go-sqlite3`, SQLite compiled in | 20.6 MB per #91 |
| `modernc.org/sqlite`, this change | 23.4 MB |

Isolated driver cost on the same flags is +2.8 MB with the amalgamation and
+5.4 MB replacing system SQLite; the release binary carries the latter because
there is no `libsqlite3` to link on Darwin.

Two existing defects this also fixes:

- The packaged binary links `libc.so.6` and needs `GLIBC_2.34`, while
  `packaging/nfpm.yaml` declares only `git` and `libsqlite3-0`. Debian 11 and
  Ubuntu 20.04 install the package and then fail at `exec` with no explanation.
  A static binary has no glibc floor and also runs on musl.
- `-tags sqlite_fts5` is inert under `-tags libsqlite3`, because the
  amalgamation it configures is not compiled. Full-text search therefore depends
  on how the user's distribution built `libsqlite3.so.0`, which nothing checks
  and the package cannot express. A compiled-in engine makes it a fact.

Scope:

- [ ] Replace `github.com/mattn/go-sqlite3` with `modernc.org/sqlite` in the ten
      stores that open a database, and change the driver name to `sqlite`. The
      DSN shorthand is unchanged: modernc accepts the same `_busy_timeout`,
      `_journal_mode`, `_foreign_keys`, and `_txlock` keys mattn does.
- [ ] Convert `Statfs_t.Bsize` in `internal/storage` so the tree builds for both
      platforms.
- [ ] Set `CGO_ENABLED=0` in the verify and release images, drop the
      `libsqlite3`/`sqlite_fts5` tags and the arm64 cross toolchain, and remove
      the SQLite runtime dependency from `packaging/nfpm.yaml`.
- [ ] Build `vole-darwin-amd64` and `vole-darwin-arm64` in the release workflow
      before the checksum step, so `SHA256SUMS` covers them.
- [ ] Build the Darwin binaries in `verify` on every push, so a platform mistake
      fails on the push instead of the tag.
- [ ] Update `DEVELOPMENT.md`, `docs/install.md`, `docs/packaging.md`, and
      `RELEASING.md`; add the macOS install section.

Acceptance criteria:

- `CGO_ENABLED=0 go build ./...` and `go test ./...` pass, and
  `CGO_ENABLED=1 go test -race ./...` still passes.
- `GOOS=darwin GOARCH=amd64|arm64 go build ./cmd/vole` produces Mach-O
  executables with no cgo and no Apple SDK.
- The release attaches both Darwin binaries, and `SHA256SUMS` names them.
- `go version -m` on a release binary lists `modernc.org/sqlite`, and the SBOM
  license gate passes with the new module set.
- `ldd` on the Linux binaries reports no dynamic dependency.

Cost, to decide on this issue: SQLite security updates stop arriving through
`apt upgrade`/`dnf upgrade` and become part of a Vole release. The SBOM names the
engine version, which makes triage possible, but tracking sqlite.org advisories
becomes this project's job.
