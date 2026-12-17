---
title: "paca: support local Windows HCS Linux guests"
state: merged
author: keenan
base: main
head: eb33a4d323331f8548a6ef243566386ea308d148
head_ref: fix/windows-local-guests
closes:
  - 01MA0GTR5HZAKJVC432WG8PCV9
created: 2026-12-16T23:28:44Z
merged_base: 61c756e4328b9d60f91ec43940cf03adf1c0c450
merged_head: 492e361685958f8201525c22b418902463e6a6ea
merged_by: keenan
merged_at: 2026-12-17T00:33:21Z
---
Fixes #482.

Local workflow runs on Windows can now execute `linux/amd64` jobs through Paca's HCS path without platform overrides or fake environment variables:

- `hostGuests` advertises `linux/amd64` on Windows when Paca's Linux HCS assets are installed (amd64 only, matching Paca's Windows support).
- `checkLinuxAssets` looks for `paca-initramfs.cpio.gz` on Windows (Paca's `linuxhcs.InitramfsName`) while keeping `initramfs.cpio.gz` elsewhere and honoring `PACA_LINUX_KERNEL`/`PACA_LINUX_INITRAMFS`. It no longer requires a `cloud-hypervisor` binary: amd64/arm64 use Paca's built-in direct KVM VMM and Windows HCS uses direct kernel boot.
- `New` resolves the default Paca home the same way the `paca` CLI does: `PACA_HOME`, then `%ProgramData%\Paca` on Windows, then `~/.paca`.
- Updated runner help text (regenerated `docs/cli.md`), `docs/workflows.md`, and `docs/runner.md`.

Validation: `go build ./...`, `go vet ./ci/execute/paca ./cmd/vole`, and new unit tests for default home resolution, guest selection on every host OS, and Windows/Linux asset checks pass. Full local docs verification also needs the paca fixes in #172/#173/#174/#175.
