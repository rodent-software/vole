---
title: "Refuse platform: windows at workflow validation"
state: merged
author: keenan
base: main
head: dbd9bfa0e923fb2eb75d0a86cbb87b558b38aa34
head_ref: fix/reject-windows-platform-jobs
closes:
  - 01MA0NQWH7M1AJZEJEVCAYJHVE
created: 2026-12-17T00:22:30Z
merged_base: 492e361685958f8201525c22b418902463e6a6ea
merged_head: e7ed00a436e836d8b4d2600b8e18b1fd9fa224c5
merged_by: keenan
merged_at: 2026-12-17T00:33:43Z
---
Closes #485.

`platform: windows` was accepted by `ci.ValidPlatform` and documented as a
workflow platform, but no Paca executor advertises or can execute a Windows
guest: steps assume `/bin/sh`, `/workspace`, `/cache`, and `/run/vole`. A job
that named windows therefore passed validation and queued with no runner able
to lease it.

Fix: `ValidPlatform` now accepts only `linux` and `macos` and rejects `windows`
with "windows guests are not supported by any Vole runner yet". Runner guest
parsing and the local `--platform` override follow the same rule. `NormalizePlatform`
still maps a Windows image manifest guest so image/job comparison keeps its own
spelling. `docs/workflows.md` now documents `linux` or `macos` and explains why
Windows is refused; `docs/cli.md` is regenerated for the changed `--platform`
help.

Verification:
- `go vet ./...`, `go build ./...`
- `go test ./ci -run 'TestJobPlatformIsRequiredAndValidated|TestParseGuest|TestNormalizePlatform'`
- `go test ./ci/agent -run TestGuestFor`
- `go test ./cmd/vole -run TestReferenceIsCurrent`
- `vole workflow check`

The full suite on this Windows host has pre-existing platform failures in
`ci/execute/paca` (test stub permissions), `ci/logs` (sync access denied), and
`cmd/vole` workflow-run tests (image names with `:` in temp paths), so the Linux
verify workflow will need to run the complete suite.
