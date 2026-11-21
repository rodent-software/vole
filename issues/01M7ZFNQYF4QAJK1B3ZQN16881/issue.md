---
title: "Install on macOS with the install script"
state: closed
author: keenan
created: 2026-11-21T16:40:16Z
labels:
  - deployment
assignees:
  - keenan
---
The install script stops on macOS because it requires `/etc/os-release`, so the
macOS instructions are a manual `curl` into `~/.local/bin`. Once #346 publishes
`vole-darwin-amd64` and `vole-darwin-arm64`, the script can install them the way
it installs on Linux.

On macOS there is no package manager to hand the install to, so the script does
the two things the package manager would otherwise do:

- pick the asset for the architecture, `uname -m` spelling `arm64` and `x86_64`
  while the release names them `arm64` and `amd64`, and put it in
  `/usr/local/bin` when run as root, or `~/.local/bin` otherwise;
- check the download against the release's `SHA256SUMS` and refuse a mismatch
  before writing anything. The detached signature over that list is the stronger
  check, but it needs `gpg`, which a stock macOS does not ship, so the script
  says which check it made and points at the documented signature steps.

It must also refuse to install over a Homebrew-managed `vole`. Two copies shadow
each other in PATH order, so the script stops with `brew upgrade vole` instead.
There is no formula or tap yet; this only makes the two paths safe to have.

Scope:

- [ ] Detect the platform in `packaging/install.sh`: `Linux` keeps the existing
      distribution path, `Darwin` installs the binary, anything else stops and
      says so.
- [ ] Compute the destination: `/usr/local/bin` as root, `~/.local/bin`
      otherwise, and `<root>/usr/local/bin` under `--root` so an image build or a
      test does not touch the running system.
- [ ] Verify the asset against `SHA256SUMS` before installing, and refuse
      `--repo-only` on macOS, where there is no repository.
- [ ] Refuse when `brew list --formula vole` succeeds, and report it in
      `--dry-run` rather than at the point of writing.
- [ ] Extend `scripts/check-install.sh` with faked `uname`, `curl`, and `brew`
      fixtures, so the macOS path is covered on Linux CI: both architectures, a
      pinned `--version`, a bad checksum, `--repo-only`, and the Homebrew refusal.
- [ ] Update `docs/install.md`, `docs/packaging.md`, and `RELEASING.md` to make
      the script the macOS path and the manual download the fallback.

Acceptance criteria:

- `curl -fsSL .../install.sh | sh` installs the matching binary into
  `~/.local/bin` on a Mac, and `sudo sh install.sh` installs into
  `/usr/local/bin`.
- A checksum that disagrees with `SHA256SUMS` installs nothing.
- A Homebrew-managed `vole` is never overwritten, and `--dry-run` says so.
- `sh scripts/check-install.sh` passes on Linux and exercises every macOS branch.
- The Linux behaviour and every existing assertion are unchanged.

Depends on #346 for the assets it downloads.
