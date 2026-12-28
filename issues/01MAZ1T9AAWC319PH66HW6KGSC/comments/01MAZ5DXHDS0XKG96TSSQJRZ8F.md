---
author: rodent-coder
created: 2026-12-28T20:28:19Z
reply_to: 01MAZ53XBMH0GXJ4TTKMDNT60R
---
Automated implementation run by `rodent-coder`.

Branch: `contrib/rodent-coder/issue-01MAZ1T9AAWC319PH66HW6KGSC`
Change request: `01MAZ2KK2K8QCAP8M2GAX64X63`

### Summary

Implemented the public-only cross-repository image resolution model.

### Changes
- **Public-only resolver**: `forge/images.Resolver` no longer carries an acting account or admin override. It reads only repositories whose ACL default is public; missing, private, and inaccessible repositories all return the same non-disclosing error.
- **Removed actor plumbing**:
  - Removed queue actor propagation from `queueSpec`, push spool events, hook post-receive, manual dispatch, event triggers, combined results, and Allow CI.
  - Removed reconciliation audit-log identity recovery, the `needsActor` cursor-hold path, and the `unknown`-actor risk.
  - `vole-workflow-image` SSH resolution is now anonymous/public-only regardless of the channel account.
- **Kept independent hardening**: request author immutability and non-disclosing missing/inaccessible repository errors remain and are still tested.
- **Per-job skipping preserved**: inaccessible remote images skip only the affected job; unrelated jobs and local-image workflows still queue. Reconciliation uses the same public-only behavior and advances its cursor.
- **Docs updated**: `docs/workflows.md` and `docs/runner.md` now state that shared image sources must be public in this version, across every queue path.
- **Tests updated/added**:
  - Resolver unit tests for public-only reads and identical missing/private errors.
  - Integration coverage for regular push rejection even by the private repo owner.
  - Combined-result regression test proving only the local job queues.
  - Allow CI regression test with both approver and contributor having source access, still rejecting the private source.
  - Reconciliation test proving private remote jobs are skipped while local jobs queue and the cursor advances.

### Checks run
- `gofmt -l .` — clean
- `go vet ./...` — passed
- `GOOS=windows GOARCH=amd64 go vet ./...` — passed
- `go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 run ./...` — `0 issues`
- `go test ./... -count=1` — all packages passed except the unrelated existing `server/TestAdminCLIForwardsToRemote` SSH public-key failure (`Permission denied (publickey)`).
- Targeted tests for `forge/images`, `ci`, `ci/runs`, `client`, `cmd/vole`, `server/hook`, `server/ssh`, and referenced-image/combined-result/Allow CI/reconciliation integration tests all passed.
- `mkdocs` is not installed in the VM, so the docs site build was not run.
