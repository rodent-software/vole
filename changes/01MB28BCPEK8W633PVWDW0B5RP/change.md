---
title: "Add scoped cross-repository library pin update proposals"
state: merged
author: rodent-coder
base: main
head: 3008f628cf21cd5a3bf0b17864643b4a308f451c
head_ref: contrib/rodent-coder/issue-01MB26XRTD5S4Q9CPZVASB17K3
closes:
  - 01MB26XRTD5S4Q9CPZVASB17K3
created: 2026-12-30T01:17:06Z
merged_base: 737b31001eb4edea3bace89c9ad5ae6f1acbab17
merged_head: e85ef7fc3a72f48e8b40de78fc7ff23c0504a8ac
merged_by: keenan
merged_at: 2026-12-30T07:32:33Z
---
Closes #674.

## What this adds
- Consumer-side `.vole/dependencies.yaml` declarations naming allowed library repositories and exact `.vole/` paths, validated at push time and read only from the consumer default branch tip.
- `vole library consumers` and `vole library pin-update` CLI commands with matching SSH verbs, permitted for account keys and scoped run credentials belonging to the library repository.
- Server-side proposal flow that checks library/consumer roles, rewrites only job-definition `uses:` pins in the declared path, verifies the target commit/paths, validates the resulting tree, creates a contributor branch and change request, audits `library.propose_update`, and rate-limits proposals. It never pushes shared branches or lands changes.
- Documentation in `docs/workflows.md`, `docs/guides/software-factory.md`, and regenerated `docs/cli.md`.

## Verification
- `gofmt -l .`
- `go vet ./...`
- `go test ./ci ./client ./server/hook ./server/ssh ./cmd/vole -count=1`
- `python3 scripts/check-links.py`
- `go run ./cmd/vole help --markdown | cmp - docs/cli.md`

## Follow-ups
The issue text notes the remaining broader design. Two follow-up issues are opened for cross-repository image pins/multi-path atomic proposals and persistent rate-limit/admin controls.
