---
title: "Use Paca v0.2.0 for the Vole release"
state: merged
author: keenan
base: main
head: 405692b67f26f9179c8f4fcebba18003cdfe4247
head_ref: release/v0.2.0
created: 2026-12-22T18:59:36Z
merged_base: 6ad9797f6397336e14e965f7bcee00b66d13da39
merged_head: 405692b67f26f9179c8f4fcebba18003cdfe4247
merged_by: keenan
merged_at: 2026-12-22T19:05:27Z
---
Pin Vole to the published rodent.software/paca v0.2.0 module instead of a v0.1.0-rc1 pseudo-version, and refresh the cloud-init deployment check to the Paca v0.2.0 package URL.

Checks run: go test ./..., python3 scripts/check-deploy.py, vole workflow check.
