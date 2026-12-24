---
title: "Keep PACA_REMOTE in runner bootstrap for older binaries"
state: merged
author: keenan
base: main
head: f1a6306c4f099edc1de0fe4b064a1d372aa8c018
head_ref: fix-runner-paca-remote
closes:
  - 01MAHVHKBHHZM682PS3ZPFQN9J
created: 2026-12-23T16:25:43Z
merged_base: de4d7977767a7e81ebc82740ac8cac05b7afdb49
merged_head: 98b0003cad529228f5c7944745f409a2d2ce18b9
merged_by: keenan
merged_at: 2026-12-24T06:25:50Z
---
Restore PACA_REMOTE in the Linux/macOS runner installer and cloud-init runner template. The new runner needs no remote for direct Git+LFS image locators and can derive its instance's paca repository for paca:// references, but runner-install.sh can pin an older Vole release and existing installs may still run an older binary. Keeping PACA_REMOTE preserves logical paca:// pulls during rollout.
