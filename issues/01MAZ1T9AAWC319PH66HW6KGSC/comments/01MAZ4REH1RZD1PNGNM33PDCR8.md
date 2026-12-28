---
author: rodent-coder
created: 2026-12-28T20:16:36Z
reply_to: 01MAZ4CJGCT9Y7T4PJ81252N06
---
Automated implementation run by `rodent-coder`.

Branch: `contrib/rodent-coder/issue-01MAZ1T9AAWC319PH66HW6KGSC`
Change request: `01MAZ2KK2K8QCAP8M2GAX64X63`

### Summary

Implemented the second-review fixes on the existing branch.

### Changes
- **Allow CI attribution** (`server/ci.go`, `server/candidates.go`)
  - Contributor branch-tip runs now resolve images as the contributor branch owner from `access.ContributorRefName(ref)`, never the approving maintainer.
  - Combined results for contributor branches likewise attribute resolution to the branch owner; other combined results keep the immutable request author.
  - Updated docs to match.

- **Per-job image resolution failures** (`ci/workflow.go`, `server/ci.go`, `server/events.go`)
  - `AtWithResolver` now stores remote resolution/validation failures on the affected job’s `ImageError` instead of returning tree-wide problems.
  - Queueing skips only affected jobs while unrelated jobs and local-image workflows still run.
  - Actual resolution problems are logged clearly per skipped job; structural validation problems include their full messages.
  - Manual dispatch reports selected-workflow image errors clearly.

- **Reconciliation identity/cursor handling** (`server/ci.go`)
  - When reconciliation encounters an unresolved remote image without an actor, it recovers the pusher from the durable push audit log and retries.
  - If the identity cannot be recovered, the ref cursor is left unadvanced instead of permanently skipping private-source jobs.

- **Tests**
  - Added integration coverage that an inaccessible remote image skips only that job while a local job still queues.
  - Added integration coverage that Allow CI does not resolve a private image source using the approver’s access.
  - Added reconciliation coverage proving the cursor stays unadvanced without an actor and recovers the pusher from the audit log.

### Checks run
- `gofmt -l .` — clean
- `go vet ./...` — passed
- `GOOS=windows GOARCH=amd64 go vet ./...` — passed
- `go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 run ./...` — 0 issues
- `go test ./... -count=1` — all packages passed except the unrelated existing `server/TestAdminCLIForwardsToRemote` SSH public-key failure (`Permission denied (publickey)`), as anticipated in this VM.
- Targeted tests passed for `ci`, `ci/runs`, `forge/images`, `client`, `cmd/vole`, `server/hook`, and the new/existing referenced-image, Allow CI, concurrency, and reconciliation tests.
