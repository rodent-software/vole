---
title: "Install Vole on macOS from the install script"
state: merged
author: keenan
base: main
head: a4a6d1e9fadeb929dc7ace3728032e94eda1a7e2
head_ref: install-macos
closes:
  - 01M7ZFNQYF4QAJK1B3ZQN16881
created: 2026-11-21T16:46:29Z
merged_base: 629df77e31a37ae5f986f4019271bb654c7c4bfc
merged_head: a4a6d1e9fadeb929dc7ace3728032e94eda1a7e2
merged_by: keenan
merged_at: 2026-11-21T19:52:43Z
---
Closes #347.

Stacked on #348 (`--base macos-cross-compile`), which publishes the Darwin
binaries this installs. Land #348 first.

## Why

The install script required `/etc/os-release`, so on a Mac it stopped and the
documented path was a manual `curl` into `~/.local/bin`. With #348 the release
publishes `vole-darwin-{amd64,arm64}`, so the one-command path can cover macOS
too.

## Implementation

- `detect()` switches on `uname -s`. `Darwin` sets the family and maps `uname
  -m`'s `arm64`/`x86_64` to the asset names; `Linux` keeps the existing
  distribution path; anything else stops and names what is supported.
- Destination: `/usr/local/bin` as root, `~/.local/bin` otherwise, and
  `<root>/usr/local/bin` under `--root` so an image build or a test never writes
  to the running system. `--help` says which platforms and flags apply where.
- The download is checked against the release's `SHA256SUMS` before anything is
  written; a missing list or a mismatched hash installs nothing. `SHA256SUMS`
  comes from the host that served the binary, so it authenticates the transfer.
  The detached signature over it needs `gpg`, which a stock macOS does not ship;
  the script says which check it made and points at
  `docs/packaging.md#verify-a-direct-download`.
- It refuses when `brew list --formula vole` succeeds, because a second copy
  would shadow the Homebrew one in `PATH` order, and `--dry-run` reports that
  instead of promising an install.
- `--repo-only` is refused on macOS, including in `--dry-run`, because there is
  no repository to configure.
- Docs: `docs/install.md` makes the script the macOS path and keeps the manual
  download as the fallback; `docs/packaging.md` and `RELEASING.md` describe the
  macOS behaviour and the Homebrew refusal.

## Verification

- `vole workflow run verify` passes, including the `install script` step.
- `scripts/check-install.sh` now fakes `uname`, `curl`, and `brew` with fixtures,
  so on Linux CI it covers: an `--root` install of the arm64 asset (bytes
  compared with the fixture), an Intel Mac getting `amd64`, `--version v0.2.0`
  naming the pinned artifact URL, the dry-run plan (asset, destination, checksum
  check, `--repo-only` refusal, Homebrew notice), a mismatched checksum installing
  nothing, `--repo-only` being refused, a Homebrew-managed `vole` never being
  overwritten, a user install landing in `$HOME/.local/bin`, and an unsupported
  OS (`FreeBSD`) being refused.
- The existing Linux assertions are unchanged and still pass.
- Manually, a faked Darwin environment installs the fixture into
  `$HOME/.local/bin`, prints the PATH hint, and logs only the asset and
  `SHA256SUMS` downloads.

## Not in this change

No Homebrew formula or tap. The refusal is what makes adding one later safe; the
formula itself is a separate repository and a separate change.
