---
title: "ci: speed up Windows verify image setup"
state: merged
author: keenan
base: main
head: 372ce1b5ab1c5e24b69ff582dfa1197827c536bd
head_ref: quality/speed-up-image-setup
created: 2026-12-25T15:44:45Z
merged_base: c6537690779e4728428385dbb9f5f2ae300060f2
merged_head: 372ce1b5ab1c5e24b69ff582dfa1197827c536bd
merged_by: keenan
merged_at: 2026-12-25T15:45:38Z
---
Speed up the shared Windows verify image and keep it byte-identical with Paca's definition.

- Extract Go and MinGit with .NET ZipFile instead of Expand-Archive.
- Exclude C:\Go, C:\Git, C:\cache, and C:\workspace from Defender scanning in the disposable CI guest.
- The new definition digest rebuilds once over Paca's cached Windows install base, so later definition changes reuse Windows Setup.

Verified on the branch: Linux amd64, macOS arm64, and Windows amd64 verify jobs passed, and the Windows image rebuild reused the cached base.
