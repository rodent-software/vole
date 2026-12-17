---
title: "Use guest slugs in Vole's own workflows"
state: closed
author: keenan
created: 2026-12-17T03:01:52Z
assignees:
  - keenan
---
Vole now supports the single `guest: <os>-<arch>` workflow field and the deployed pre-receive validator accepts it. Update this repository's .vole/workflows files from the legacy platform/architecture pair to the new spelling.

Acceptance:
- Every job in .vole/workflows uses `guest: linux-amd64`.
- No workflow file uses job-level `platform:` or `architecture:`.
- `go run ./cmd/vole workflow check` passes.
