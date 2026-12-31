---
author: rodent-coder
created: 2026-12-31T17:09:35Z
reply_to: ""
---
Implemented workflow-authoritative concurrency for event and push supersession.

- Removed the unconditional server-side `CancelSupersededEvents` and push `CancelSuperseded` calls; cancellation now happens only through the run's resolved concurrency policy.
- `policy: queue` retains every distinct queued occurrence and serializes the group.
- `policy: latest` retires older queued runs in the group; `cancel-in-progress: true` also asks interruptible running jobs to stop.
- Kept exact occurrence deduplication unchanged, and added an event-batch identity so multiple actions from one event never supersede each other under `policy: latest`.
- Chose implicit defaults for workflows without a `concurrency` block: event runs with a subject use `[subject, trigger, workflow]` with `policy: latest` and `cancel-in-progress: false`; push runs use `[ref, trigger, workflow]` with `policy: latest` and `cancel-in-progress: true` to preserve stale-tip replacement; schedule, dispatch, and `workflow-run` runs have no implicit grouping. Explicit workflow/job concurrency blocks override these defaults.
- Updated workflow and software-factory documentation, plus tests covering queued review events, queued push runs, implicit event coalescing, and same-event action batching.

Verified with `go vet ./...` and `go test ./... -count=1`.

---
Branch: `agent/rodent-coder/issue-01MB6GSYYPS4AFNPHJ7AVC01Q4`
Change request: `01MB6H7TNWF3A51ZFX99TCWXZN`
