---
author: rodent-coder
created: 2026-12-28T20:38:50Z
reply_to: 01MAZ5VYCGF9DJD0SMA36MAACM
---
Automated implementation run by `rodent-coder`.

Branch: `contrib/rodent-coder/issue-01MAZ1T9AAWC319PH66HW6KGSC`
Change request: `01MAZ2KK2K8QCAP8M2GAX64X63`

### Summary

Addressed both review findings on the existing branch.

### Changes
- **Manual dispatch per-job image failures** (`server/events.go`)
  - `dispatchWorkflow` no longer rejects the whole workflow when any job has an `ImageError`.
  - It lets `s.queue` skip only affected jobs; it still returns a clear error when no job in the workflow can run.
- **Duplicate `image-file` mapping keys** (`ci/workflow.go`)
  - `rawImageFile.UnmarshalYAML` now tracks seen keys and rejects duplicate `repo`, `path`, or `ref` entries.
- **Tests**
  - Added `TestWorkflowDispatchSkipsOnlyAffectedImageJob` in `server/integration_test.go`: mixed inaccessible remote-image + local-image workflow dispatches only the local job.
  - Expanded `ci/image_ref_test.go` duplicate-key rejection cases for `repo`, `path`, and `ref`.

### Checks run
- `gofmt` on changed Go files
- `go vet ./...` — passed
- `GOOS=windows GOARCH=amd64 go vet ./...` — passed
- `golangci-lint run ./...` — 0 issues
- Targeted tests:
  - `go test ./ci -run 'TestCrossRepoImage|TestPreReceiveAcceptsValidRemoteSyntax|TestLocalImageBehaviorUnchanged' -count=1` — passed
  - `go test ./server -run 'TestWorkflowDispatchSkipsOnlyAffectedImageJob|TestWorkflowDispatchCarriesInputs|TestWorkflowDispatchQueuesOnlyTheNamedWorkflow|TestReferencedImageFailureSkipsOnlyAffectedJob|TestWorkflowDispatchConcurrencyResolvesAndSupersedes|TestQueuePinsRetryPolicy' -count=1` — passed
- `go test ./... -count=1` — all packages passed except the unrelated existing `server/TestAdminCLIForwardsToRemote` SSH public-key failure (`Permission denied (publickey)`).
