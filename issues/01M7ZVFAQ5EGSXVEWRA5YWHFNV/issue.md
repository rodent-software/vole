---
title: "Install and run Vole on macOS with launchd and Homebrew"
state: closed
author: keenan
created: 2026-11-21T20:06:29Z
labels:
  - deployment
assignees:
  - keenan
---
Two Linux binaries are merged, so a Mac can install and run Vole. What it cannot do is install it the way a package installs it on Linux: there is no launchd definition, no `vole` account, no config or data location, and no upgrade path. `docs/deploy/index.md` is `systemd`, `/var/lib/vole`, and `/etc/vole` from the first command to the last.

The macOS equivalent should be a Homebrew tap whose formula carries the binary and a `service` block, so `brew install`, `brew services start vole`, and `brew upgrade` cover the lifecycle. A LaunchDaemon variant is also needed for anything that must bind a privileged port or run as a service account.

Scope:

- [ ] `rodent-software/homebrew-tap` with `Formula/vole.rb`: per-architecture `url` and `sha256` from the release's own `SHA256SUMS`, `bin.install`, `service do` for `vole serve` with a log path, and `livecheck`.
- [ ] An autobump workflow in the tap that reads a published release's `SHA256SUMS` and fails if a downloaded asset does not match it.
- [ ] Choose and document the paths: `etc/vole/vole.toml`, `var/vole` (Homebrew prefix), and how a LaunchDaemon install differs.
- [ ] A service-account story for the daemon variant (`_vole`), and what the agent variant can and cannot do.
- [ ] `docs/deploy/` gains a macOS page; the Linux page keeps its systemd content and cross-links.
- [ ] Say plainly what launchd does not give us: no `ProtectSystem`, `PrivateTmp`, `PrivateDevices`, or `RestrictAddressFamilies` equivalent, so the macOS service is sandboxed by users and file modes only.

Acceptance criteria:

- On a clean Mac, `brew install rodent-software/tap/vole`, `brew services start vole`, and `vole version` work, and `brew upgrade vole` replaces the binary.
- The formula's checksum agrees with the release `SHA256SUMS`; a mismatch fails the bump rather than the install.
- A reader can tell from the docs which of the two service variants to pick and what each exposes.
