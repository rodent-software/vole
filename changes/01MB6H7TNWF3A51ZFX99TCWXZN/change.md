---
title: "Make event supersession respect workflow concurrency policy"
state: merged
author: rodent-coder
base: main
head: 6229edcd08e3fa6eeb0e73234e333271efcfacc0
head_ref: agent/rodent-coder/issue-01MB6GSYYPS4AFNPHJ7AVC01Q4
closes:
  - 01MB6GSYYPS4AFNPHJ7AVC01Q4
created: 2026-12-31T17:09:24Z
merged_base: 61f0fc22dd86ee5f4dd75c04c8f6dd159e77b95f
merged_head: be8b121b543f12a8ebd84c9386efd13c14d0b885
merged_by: keenan
merged_at: 2026-12-31T17:32:00Z
---
Makes workflow `concurrency` settings the single source of truth for superseding cancellation and documents implicit defaults for workflows without a `concurrency` block.

## Changes

- Removes unconditional event-subject supersession and push-ref supersession from `server/ci.go`; `Enqueue`/`applyConcurrencyTx` now apply all superseding based on the run's resolved concurrency group and policy.
- Adds implicit concurrency defaults when neither job nor workflow declares a block:
  - Event runs with a subject: `[subject, trigger, workflow]`, `policy: latest`, `cancel-in-progress: false`.
  - Push runs: `[ref, trigger, workflow]`, `policy: latest`, `cancel-in-progress: true`.
  - Schedule, manual dispatch, and `workflow-run` runs: no implicit group.
- Adds an event-batch field so all actions queued by one repository event are retained together and do not supersede each other under `policy: latest`.
- Leaves exact occurrence deduplication on the existing unique run key, separate from cancellation policy.
- Updates `docs/workflows.md` and `docs/guides/software-factory.md` with the default and `policy: queue` guarantees.
- Adds tests for queued event/review preservation, queued push preservation, implicit event coalescing, and same-event action batches.

## Verification

- `go vet ./...`
- `go test ./... -count=1`
