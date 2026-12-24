---
title: "Use direct Git+LFS locators in repository image definitions"
state: merged
author: keenan
base: main
head: 1424fea6564c8b7500985a314aaf75c2406fd727
head_ref: direct-paca-image-locators
closes:
  - 01MAHXBPP2GXJAHSA65BQDNNS4
created: 2026-12-23T16:57:42Z
merged_base: 98b0003cad529228f5c7944745f409a2d2ce18b9
merged_head: 14ce3cd679f4f30b7d13e8fa1854e1f6324175a3
merged_by: keenan
merged_at: 2026-12-24T06:25:58Z
---
With all runners on v0.3.1, the repository's image definitions can use self-contained Git+LFS locators instead of logical paca:// references. Replaces the base in .vole/images/verify.yaml and .vole/images/release.yaml with ssh://git@rodent.software/paca.git/images/...; behavior and pinned digest are unchanged. Checked with vole workflow check and go test ./ci/....
