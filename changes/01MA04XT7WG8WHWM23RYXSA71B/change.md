---
title: "Add first-class CI coverage reports"
state: merged
author: keenan
base: main
head: 61c756e4328b9d60f91ec43940cf03adf1c0c450
head_ref: ci-coverage
closes:
  - 01MA03BFWY484NJ0D34JHCZKV1
created: 2026-12-16T19:23:04Z
merged_base: acc592e0ef5b3378d1c7060fa9bcccd4dc9c8c57
merged_head: 61c756e4328b9d60f91ec43940cf03adf1c0c450
merged_by: keenan
merged_at: 2026-12-17T00:33:14Z
---
Adds first-class coverage reports to CI jobs and change requests, implementing #480.

## What changed

- **Workflow schema:** a job may declare one `coverage:` report (`path` and `format`). Paths are literal checkout-relative files; formats are `go-coverprofile`, `lcov`, and `cobertura`. Validation happens at push time, the declaration is pinned into queued runs, and the runner revalidates it before acting.
- **Runner ingestion:** after a successful job, the runner uploads the raw report through the existing SSH object transfer and reports its pointer in the finish record. A missing declared report fails the job; a failed job publishes no coverage.
- **Server parsing:** new `internal/coverage` bounded parsers produce one canonical line model, normalising source paths to checkout-relative paths and mapping Go coverprofile import paths through the committed `go.mod`. Parse failures are recorded with the attempt without discarding the successful test result.
- **Storage and GC:** parsed summaries and per-file line ranges are stored in the instance queue (`run_coverage*` tables, schema version 4). The raw report stays in the content-addressed object store and is a GC root alongside artifacts; coverage objects count as CI outputs in storage status.
- **UI and CLI:** the run page shows coverage totals, per-file breakdown, parse status, and a raw report download. Change-request Files tabs annotate added lines and show changed-line coverage, unioning multiple reports by line. `vole run show` prints the coverage summary.
- **Docs:** `docs/workflows.md`, `docs/runner.md`, and generated `docs/cli.md` are updated.

## Verification

- `gofmt -l .` clean
- `go vet ./...` clean
- `go build ./...` clean
- `go test ./internal/coverage ./ci/... ./server/web ./server/ssh ./cmd/vole` passed
- `CGO_ENABLED=1 go test -race ./internal/coverage ./ci/runs ./server/web` passed
- New end-to-end server tests cover a real runner workflow upload, run page and download, CLI `run show`, GC survival, change-request added-line coverage, missing-report failure, and malformed-report preservation.
- `vole workflow check` passed
- `python3 scripts/check-links.py` and the generated `docs/cli.md` diff check passed
- A full parallel `go test ./...` run hit unrelated server integration timeouts under load; the named failures (`TestWorkflowUsesAFileImage`, `TestNonFastForwardLandingWaitsForTheCombinedResult`, `TestPushRunsWorkflow`, `TestFilteredEventTriggersQueueOnlyMatchingRuns`, `TestANewerChangeRequestEventCancelsTheOlderQueuedSet`) all passed when rerun together.
- The full `vole workflow run verify` VM workflow was not run here because Paca and its guest assets are not available in this environment.
