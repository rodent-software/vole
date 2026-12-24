---
title: "Support from-scratch image-file definitions"
state: merged
author: keenan
base: main
head: 28b82c0b21740351a2dbde439c9b1b41813ad145
head_ref: feat/scratch-images
created: 2026-12-24T05:23:00Z
merged_base: 14ce3cd679f4f30b7d13e8fa1854e1f6324175a3
merged_head: 7c40415e37940f6f168fcdba0d4bc47904c74c34
merged_by: keenan
merged_at: 2026-12-24T06:26:06Z
---
Supports `.vole/images` Pacafiles that declare `from: scratch`, consuming Paca's new bootstrap catalog and `paca build` support (Paca change https://rodent.software/paca/changes/01MAK80XT04FYK7VX14YYYV0NV).

Changes:
- `ci.ParseImage` accepts scratch definitions, validates the matching platform bootstrap, and continues to pin definition text by digest.
- `paca.Executor.prepareDefinition` delegates scratch image-file builds to `paca build -f <temp> -t paca://local/<vole-image>:latest`, then merges `image.env` as before. Derived image-file builds and normal image refs are unchanged.
- Bumps `rodent.software/paca` to the branch build containing the scratch schema/catalog.
- Tests cover scratch parsing, platform mismatch, catalog aliases, and the scratch executor path.
- Docs describe catalog aliases and scratch image-file behavior.

Verification:
- `go test ./ci ./ci/execute/paca` passes.
- `go test ./ci/...` passes.
- `go vet ./...` and `go build ./cmd/vole` pass.

Note: runners need a Paca binary containing the scratch/catalog support before using these definitions; current deployed runners with older Paca binaries will report an unknown bootstrap field/unsupported version.
