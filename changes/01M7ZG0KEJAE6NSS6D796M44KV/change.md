---
title: "Cross-compile macOS binaries with the pure-Go SQLite driver"
state: merged
author: keenan
base: main
head: 629df77e31a37ae5f986f4019271bb654c7c4bfc
head_ref: macos-cross-compile
closes:
  - 01M7ZFNCCJDTS2V5RTYQS9QQ84
created: 2026-11-21T16:46:12Z
merged_base: 8cdf2f6be923b2d9beee20a36914be5545bd993f
merged_head: 629df77e31a37ae5f986f4019271bb654c7c4bfc
merged_by: keenan
merged_at: 2026-11-21T17:30:06Z
---
Closes #346.

## Why

The release published only Linux binaries, and `GOOS=darwin` did not even
compile: `syscall.Statfs_t.Bsize` is `uint32` on Darwin and `int64` on Linux.
Even fixed, the cgo SQLite driver needed an Apple SDK and a Darwin C toolchain on
a Linux runner, which we cannot distribute.

This returns to `modernc.org/sqlite`, the driver the project used before #91.
That reversal is deliberate: #91 traded a self-contained binary for size and
query speed, and this trades them back for a source tree that produces every
artifact we publish with `CGO_ENABLED=0`.

## Implementation

- Ten stores swap the blank import and the driver name (`sqlite3` → `sqlite`).
  The DSN shorthand is untouched: modernc accepts the same `_busy_timeout`,
  `_journal_mode`, `_foreign_keys`, and `_txlock` keys mattn accepts, so no
  connection tuning changed.
- `internal/storage` converts `Bsize` once, which is the only Darwin
  portability defect in the tree.
- The verify and release images set `CGO_ENABLED=0`, drop the
  `libsqlite3`/`sqlite_fts5` tags, and no longer install `libsqlite3-dev`,
  `gcc-aarch64-linux-gnu`, or the arm64 architecture. Only the race step turns
  cgo back on, because the race runtime requires it.
- The release builds `dist/vole-darwin-{amd64,arm64}` (with the same
  `-trimpath -ldflags "-s -w -buildid="` flags) before the checksum step, so
  `SHA256SUMS` and `SHA256SUMS.asc` cover them and the channel serves them.
- `verify` builds both Darwin binaries on every push, so the next platform
  mistake fails on the push instead of the tag.
- `packaging/nfpm.yaml` depends on `git` only; the three SQLite override blocks
  are gone.
- Docs: `DEVELOPMENT.md`, `docs/install.md` (new macOS section), `docs/packaging.md`,
  `RELEASING.md`. `docs/cli.md` is unchanged.

Two defects this removes from what we ship:

- The packaged binary needed `GLIBC_2.34` while the package declared no `libc6`
  dependency, so Debian 11 and Ubuntu 20.04 installed a package that then failed
  at `exec`. The Linux binaries are now static, so there is no libc floor, and
  they also run on musl.
- `-tags sqlite_fts5` was inert under `-tags libsqlite3`: the amalgamation it
  configures was never compiled, so full-text search depended on how the user's
  distribution built `libsqlite3.so.0`. The engine is now compiled in, and FTS5
  is present by construction.

## Verification

- `vole workflow run verify` passes end to end, including the new `macOS
  binaries` step (`dist/vole-darwin-amd64`, `dist/vole-darwin-arm64`).
- `CGO_ENABLED=0 go test ./...` and `CGO_ENABLED=1 go test -race ./...` pass;
  `GOOS=darwin` `go vet` passes for both architectures.
- License gate: 27 modules, all within `licenses.toml`; no allowlist change
  needed. The SBOM now names the engine version instead of an unidentifiable
  system library.
- Release-flag sizes: linux/amd64 23.4 MB, linux/arm64 21.9 MB, darwin/amd64
  23.7 MB, darwin/arm64 22.2 MB. `ldd` reports no dynamic dependency on the Linux
  binaries; the Darwin ones carry Go's ad-hoc signature.
- Rebuilding a Darwin binary twice produces identical bytes.
- A real instance created with the new binary passes `vole admin db check` on
  all four databases, and `vole admin db backup` (`VACUUM INTO ?`) works.
- Existing database files need no migration: same file format, same WAL and
  `_txlock=immediate` behaviour.

## To decide on landing

SQLite security updates stop arriving through `apt upgrade`/`dnf upgrade` and
become part of a Vole release. The SBOM naming the engine is what makes that
triage possible; tracking sqlite.org advisories becomes this project's job. If
that is unacceptable, the alternative is the `zig cc` cross-build discussed on
#346, which keeps system SQLite and adds no size.
