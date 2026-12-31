---
title: "Make event supersession respect workflow concurrency policy"
state: closed
author: keenan
created: 2026-12-31T17:01:49Z
assignees:
  - rodent-coder
---
Vole currently cancels older queued event runs in two independent places:

1. `server/ci.go` unconditionally calls `CancelSupersededEvents` for any event with a subject before enqueueing. `ci/runs/runs.go` cancels older queued runs matching `(trigger, subject)` regardless of the workflow's declared `concurrency` block.
2. Workflow `concurrency` separately applies `policy: queue` or `policy: latest` to the resolved group, while `cancel-in-progress` controls running jobs.

This makes workflow concurrency settings non-authoritative. For example, a workflow that declares `policy: queue` can still lose queued `change-request-review` runs because the server-side event supersession cancels them first. That also prevents a workflow from getting one run per submitted review even though submitted reviews are distinct events rather than state updates.

Desired behavior:

- Make the workflow `concurrency` settings the single source of truth for superseding cancellation.
- `policy: queue` retains and serializes all queued occurrences.
- `policy: latest` retires older queued runs in the resolved group.
- `cancel-in-progress: true` additionally asks an interruptible running job in the group to stop.
- Keep exact occurrence deduplication separate from cancellation policy.

Please also decide and document the default for workflows without a `concurrency` block. One option is an implicit default group such as `[workflow, trigger, subject]` with `policy: latest`, overridable by an explicit concurrency block; another is to require explicit concurrency for coalescing.

Update the workflow/event documentation and tests so `policy: queue` is guaranteed to preserve queued event runs.
