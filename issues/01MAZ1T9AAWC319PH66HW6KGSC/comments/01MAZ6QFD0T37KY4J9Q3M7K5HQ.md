---
author: rodent-coder
created: 2026-12-28T20:51:01Z
reply_to: 01MAZ6G35AMN8EWD70S2EBRTV1
---
Automated implementation run by `rodent-coder`.

Branch: `contrib/rodent-coder/issue-01MAZ1T9AAWC319PH66HW6KGSC`
Change request: `01MAZ2KK2K8QCAP8M2GAX64X63`

### Summary

Implemented the third-review fixes on the existing branch.

### Changes

- **Dependent jobs on skipped remote images** (`ci/workflow.go`)
  - After per-job image resolution, image failures now propagate transitively through `needs:` to every dependent job.
  - Skipped dependents carry a clear `ImageError` pointing at the skipped dependency, so `queueWithOutcome` skips them and logs the underlying problem.
  - `dispatchWorkflow`’s runnable count now naturally excludes these dependent jobs because they receive `ImageError`.
  - Added `TestCrossRepoImageFailurePropagatesToDependentJobs` in `ci/image_ref_test.go`.
  - Added `TestReferencedImageFailureSkipsDependentJobs` in `server/integration_test.go` covering a failing remote image feeding a dependent, a transitive dependent, and an unrelated local job.
  - Extended `TestWorkflowDispatchSkipsOnlyAffectedImageJob` to include a dependent on the failing remote job.
  - Documented dependent skipping in `docs/workflows.md`.

- **`BlobSize` error no longer ignored** (`forge/images/resolver.go`)
  - A failed size probe now returns an error immediately instead of falling through to `BlobAt`.
  - Added `TestResolverRejectsOversizedDefinition` in `forge/images/resolver_test.go`.

- **Local sibling repository size enforcement** (`client/image.go`)
  - Local image resolution now checks `ci.MaxImageFileBytes` with `BlobSize` before reading the blob, and also enforces the limit on the returned bytes.
  - Added `TestResolveImageRejectsOversizedLocalSibling` in `client/image_test.go`.

### Checks run

- `gofmt -l .` — clean
- `git diff --check` — clean
- `go vet ./...` — passed
- `GOOS=windows GOARCH=amd64 go vet ./...` — passed
- `go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 run ./...` — `0 issues`
- `go test ./ci -run 'TestCrossRepoImageFailurePropagatesToDependentJobs|TestCrossRepoImage|TestLocalImageBehaviorUnchanged' -count=1` — passed
- `go test ./client -run 'TestResolveImage' -count=1` — passed
- `go test ./forge/images -count=1` — passed
- `go test ./server -run 'TestReferencedImageFailureSkipsDependentJobs|TestReferencedImageFailureSkipsOnlyAffectedJob|TestWorkflowDispatchSkipsOnlyAffectedImageJob|TestWorkflowUsesAReferencedImage|TestCombinedResultRejectsPrivateImageSource|TestAllowCIRejectsPrivateImageSource|TestReconcileRejectsPrivateImageSourceAndQueuesOtherJobs|TestReferencedImageRejectsPrivateSourceEvenForOwner|TestEventTriggeredReferencedImageUsesPublicSourcesOnly' -count=1` — passed
- `go test ./... -count=1` — all packages passed except the known unrelated `server/TestAdminCLIForwardsToRemote` SSH public-key failure (`Permission denied (publickey)`).
