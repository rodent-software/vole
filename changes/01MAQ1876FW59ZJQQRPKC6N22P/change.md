---
title: "ci: speed up Windows verify image setup"
state: merged
author: keenan
base: main
head: 4617fa6ee9ce8ee0292c43899e2f0c1143aedd88
head_ref: quality/windows-chain-rebuilds
created: 2026-12-25T16:41:23Z
merged_base: 372ce1b5ab1c5e24b69ff582dfa1197827c536bd
merged_head: 4617fa6ee9ce8ee0292c43899e2f0c1143aedd88
merged_by: keenan
merged_at: 2026-12-25T16:42:03Z
---
Update Vole's shared Windows verify image definition to match Paca's faster setup, and document the cached base chain.

- Defender exclusions are set before extraction, and Go and MinGit download with curl.exe into the excluded C:\cache directory.
- The definition stays byte-for-byte identical with Paca's `.vole/images/windows-verify.yaml`, so both repositories share one prepared image.
- Document that Windows images reuse Paca's cached install base and keep a host-local VHDX chain.

Verified on the branch: Linux amd64, macOS arm64, and Windows amd64 jobs pass; the Windows image rebuild took 43.5s of build steps in setup.
