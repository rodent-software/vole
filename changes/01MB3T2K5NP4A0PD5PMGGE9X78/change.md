---
title: "Remove library pin update command and declarations"
state: merged
author: rodent-coder
base: main
head: 5c4f507ad108795cde7f779b955cf93fe03c8bfa
head_ref: contrib/rodent-coder/remove-library-pin-update
created: 2026-12-30T15:46:06Z
merged_base: 427b0813f271425c85bd97fdf1d9465d420a945a
merged_head: 5c4f507ad108795cde7f779b955cf93fe03c8bfa
merged_by: keenan
merged_at: 2026-12-30T15:57:51Z
---
Remove the cross-repository library pin-update feature so pins are bumped only through ordinary branches and change requests.

## Removed
- `vole library consumers` and `vole library pin-update` CLI commands and client helpers.
- Server SSH verbs `vole-library-consumers` and `vole-library-pin-update`, their run-credential allowances, dispatch, rate limits, audit action, and branch creation path.
- `.vole/dependencies.yaml` parsing/validation and the special pre-receive handling.
- `ci.UpdateLibraryJobPins`, library proposal tests, docs section, CLI reference entries, and product guide text.
- `hook.CheckBranchProposal`, which existed only for the server-created proposal branch.

## Replacement
Update a consumer's `uses:` pin through a normal change request in the consumer repository. Normal ACLs, required checks, path rules, reviews, and approvals apply; no special cross-repository command or declaration is involved.

## Verification
- `gofmt -l .`
- `go vet ./...`
- `go test ./ci/... ./client ./cmd/vole ./server/hook ./server/ssh -count=1`
- `python3 scripts/check-links.py`
- `go run ./cmd/vole help --markdown > docs/cli.md`

Closes #678
Closes #679
