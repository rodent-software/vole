---
title: "Keep PACA_REMOTE in runner bootstrap for older binaries"
state: closed
author: keenan
created: 2026-12-23T16:25:27Z
labels:
  - bug
  - ci
assignees:
  - keenan
---
Change request #611 merged direct Git+LFS image locators and a fallback to the instance's paca repository, and removed PACA_REMOTE from runner-install.sh and the cloud-init runner template. That breaks a new bootstrap pinning an older Vole release (--version) or reconfiguring an existing runner that still runs an older binary: existing paca:// workflows then fail with "no Git LFS remote configured" until the binary is updated.

Keep writing PACA_REMOTE in the Linux, macOS, and cloud-init runner setups for backwards compatibility; direct locators still need no remote.
