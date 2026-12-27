---
title: "Add workflow concurrency groups and interruptible jobs"
state: merged
author: keenan
base: main
head: 4d6fd27b96cb3b1713398dd7003108f277f0aaa5
head_ref: feature/concurrency-groups
created: 2026-12-27T22:01:21Z
merged_base: 076a76e1418f3a91d4d81568cc23cb230c25ae42
merged_head: 4d6fd27b96cb3b1713398dd7003108f277f0aaa5
merged_by: keenan
merged_at: 2026-12-27T22:11:24Z
---
Add explicit, typed concurrency groups for workflow runs and individual jobs.

## Workflow syntax

- Add `concurrency` at workflow level and per job; a job-level block overrides
  the workflow default.
- `group` accepts one selector or a list of up to 8 typed selectors:
  `ref`, `branch`, `workflow`, `job`, `trigger`, `entity`, `issue`,
  `change-request`, `comment`, `subject`, `workflow-run`, or `literal:<name>`.
  There are no expressions; selectors are validated against every trigger that
  can queue the workflow.
- `policy` is `queue` (default; serialize matching runs) or `latest` (newest
  run retires older queued work in the group).
- `cancel-in-progress: true` is allowed only with `policy: latest` and asks
  interruptible running jobs in the group to stop.
- Add job `interruptible` (default `true`). `interruptible: false` protects a
  running migration or deployment; queued work remains supersedable.

## Queue semantics and visibility

- Resolve and pin the canonical group key on queued runs. Group keys are
  repo-scoped and escaped so selector values cannot collide.
- `queue` policy allows at most one active workflow occurrence per group while
  jobs within that occurrence may run in parallel; a job-level group serializes
  the jobs that name it.
- `latest` cancels older queued runs and their dependents, and records
  `superseded_by` plus `cancel_actor: concurrency:<run-id>`. With
  `cancel-in-progress`, interruptible running jobs are asked to stop; the
  successor cannot be leased until the old attempt releases its lease, so two
  jobs in the group never overlap.
- Lease enforcement is server-side and works across runners. Rerunning a
  superseded run clears the superseded marker; requeued runs still obey the
  active group.
- Run pages and `vole run show` show the concurrency group, policy, scope,
  interruptibility, and superseded-by link. Live run polling includes the new
  state.
- Add SQLite schema version 9 columns/index and migration coverage for existing
  databases.

## Tests and docs

- Parser and validation tests for selectors, duplicate/ordering rules, policy
  combinations, trigger availability, job overrides, and resolution escaping.
- Store tests for queue serialization, independent groups, latest queued
  retirement, dependency cascade, cancel-in-progress, non-interruptible jobs,
  sibling jobs, workflow-level parallel jobs, lease release, and requeue.
- Server tests for workflow-dispatch resolution/supersession, issue/comment
  entity selectors, pinned interruptibility, and run-page provenance.
- Updated workflow reference, software-factory guide, and local-run behavior.
