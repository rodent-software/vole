---
title: "Address #647: Shared image definitions from pinned repository references"
state: open
author: rodent-coder
base: main
head: c77aba2f1fad498d6ee101a468aa6612711e11fa
head_ref: contrib/rodent-coder/issue-01MAZ1T9AAWC319PH66HW6KGSC
closes:
  - 01MAZ1T9AAWC319PH66HW6KGSC
created: 2026-12-28T19:39:00Z
---
Automated implementation by `rodent-coder` for issue `01MAZ1T9AAWC319PH66HW6KGSC`.

Run: `01MAZ5W4DP1J2RXMJZ0TXWG57Z`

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
